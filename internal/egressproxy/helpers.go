package egressproxy

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jakubdyszkiewicz/isodev/internal/config"
)

// Credential helpers release a credential into a container: the output of a
// host command from the configuration. That is what the rest of the proxy
// avoids, so a helper is only for a credential the proxy can't add to
// requests, and by default each release needs the user's approval in a dialog
// on the host.

const (
	// helperTimeout bounds the helper command.
	helperTimeout = 60 * time.Second
	// promptTimeout is how long an approval dialog waits before it denies.
	promptTimeout = 2 * time.Minute
	// denyCooldown is how long requests are refused without a dialog after a
	// denial, so that a retrying program can't wear the user down.
	denyCooldown = time.Minute
	// maxHelperOutput bounds the credential.
	maxHelperOutput = 1 << 20
)

// Decision is the user's answer to an approval prompt.
type Decision int

const (
	Deny Decision = iota
	AllowOnce
	AlwaysAllow
)

// PromptRequest is what an approval prompt shows. All of it comes from the
// host: the helper from the configuration, and the container from its token.
type PromptRequest struct {
	Helper    string
	Container string
	// Workspace is the container's workspace directory, if known.
	Workspace string
	Timeout   time.Duration
}

// ErrPromptUnsupported reports that this system can't show approval prompts.
var ErrPromptUnsupported = errors.New("approval prompts are not supported on this system")

// PromptUser asks the user to approve a request with a dialog on the host.
func PromptUser(req PromptRequest) (Decision, error) { return promptUser(req) }

type approvalKey struct{ container, helper string }

// approvals remembers the user's decisions. They live in memory only, so
// restarting the proxy forgets them.
type approvals struct {
	mu      sync.Mutex
	always  map[approvalKey]bool
	denied  map[approvalKey]time.Time
	pending map[approvalKey]*pendingPrompt
	// dialog shows one dialog at a time.
	dialog sync.Mutex
}

type pendingPrompt struct {
	done     chan struct{}
	decision Decision
	err      error
}

// helperError is a refused or failed request, with the HTTP status for it.
type helperError struct {
	status int
	msg    string
}

func (e helperError) Error() string { return e.msg }

// approve decides whether container gets the helper's output, asking the
// user if needed. Requests that arrive while a dialog for the same container
// and helper is open share its answer.
func (s *Server) approve(container, name string, helper config.CredentialHelper) (string, error) {
	if helper.Approval == config.ApprovalAlways {
		return "allowed by the configuration", nil
	}
	key := approvalKey{container, name}
	a := &s.approvals
	a.mu.Lock()
	if a.always[key] {
		a.mu.Unlock()
		return "always allowed", nil
	}
	if until, ok := a.denied[key]; ok && time.Now().Before(until) {
		a.mu.Unlock()
		return "", helperError{http.StatusForbidden, fmt.Sprintf("the request was denied on the host; requests are refused for another %s", time.Until(until).Round(time.Second))}
	}
	p := a.pending[key]
	if p == nil {
		p = &pendingPrompt{done: make(chan struct{})}
		if a.pending == nil {
			a.pending = map[approvalKey]*pendingPrompt{}
		}
		a.pending[key] = p
		go func() {
			a.dialog.Lock()
			p.decision, p.err = s.Prompt(PromptRequest{Helper: name, Container: container, Workspace: s.workspace(container), Timeout: promptTimeout})
			a.dialog.Unlock()
			a.mu.Lock()
			delete(a.pending, key)
			switch {
			case p.err != nil:
			case p.decision == AlwaysAllow:
				if a.always == nil {
					a.always = map[approvalKey]bool{}
				}
				a.always[key] = true
			case p.decision == Deny:
				if a.denied == nil {
					a.denied = map[approvalKey]time.Time{}
				}
				a.denied[key] = time.Now().Add(denyCooldown)
			}
			a.mu.Unlock()
			close(p.done)
		}()
	}
	a.mu.Unlock()
	<-p.done
	switch {
	case errors.Is(p.err, ErrPromptUnsupported):
		return "", helperError{http.StatusForbidden, "this helper needs approval in a dialog, which the host can't show; set approval: always for it in egress_proxy.credential_helpers"}
	case p.err != nil:
		s.logf("credential helper %s: approval prompt: %v", name, p.err)
		return "", helperError{http.StatusForbidden, "the host couldn't ask for approval; see the proxy's log"}
	case p.decision == Deny:
		return "", helperError{http.StatusForbidden, "the request was denied on the host"}
	case p.decision == AlwaysAllow:
		return "always allowed", nil
	}
	return "allowed once", nil
}

func (s *Server) workspace(container string) string {
	if s.Workspace == nil {
		return ""
	}
	return s.Workspace(container)
}

type cachedOutput struct {
	output  []byte
	expires time.Time
}

// helperOutput returns the helper's output, from the cache if it allows.
func (s *Server) helperOutput(ctx context.Context, name string, helper config.CredentialHelper) ([]byte, error) {
	// One run at a time per helper, so a burst of requests fills the cache once.
	defer s.refreshes.lock("helper:" + name)()
	s.helperMu.Lock()
	cached, ok := s.helperCache[name]
	s.helperMu.Unlock()
	if ok && time.Now().Before(cached.expires) {
		return cached.output, nil
	}
	out, err := RunCredentialHelper(ctx, helper)
	if err != nil {
		return nil, err
	}
	if ttl := helper.CacheDuration(); ttl > 0 {
		s.helperMu.Lock()
		if s.helperCache == nil {
			s.helperCache = map[string]cachedOutput{}
		}
		s.helperCache[name] = cachedOutput{output: out, expires: time.Now().Add(ttl)}
		s.helperMu.Unlock()
	}
	return out, nil
}

// RunCredentialHelper runs the helper's command on the host and returns its
// standard output. The error of a failed command includes its standard
// error, which is for the host's eyes only.
func RunCredentialHelper(ctx context.Context, helper config.CredentialHelper) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, helperTimeout)
	defer cancel()
	env := os.Environ()
	keys := make([]string, 0, len(helper.Environment))
	for k := range helper.Environment {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		env = append(env, k+"="+helper.Environment[k])
	}
	program, err := lookPath(helper.Command[0], helper.Environment["PATH"])
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, program, helper.Command[1:]...)
	cmd.Env = env
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		detail := strings.TrimSpace(stderr.String())
		if len(detail) > 2000 {
			detail = detail[:2000] + "..."
		}
		if ctx.Err() != nil {
			return nil, fmt.Errorf("%s didn't finish in %s", helper.Command[0], helperTimeout)
		}
		if detail == "" {
			return nil, fmt.Errorf("%s: %w", helper.Command[0], err)
		}
		return nil, fmt.Errorf("%s: %w: %s", helper.Command[0], err, detail)
	}
	if stdout.Len() == 0 {
		return nil, fmt.Errorf("%s printed nothing", helper.Command[0])
	}
	if stdout.Len() > maxHelperOutput {
		return nil, fmt.Errorf("%s printed more than %d bytes", helper.Command[0], maxHelperOutput)
	}
	return stdout.Bytes(), nil
}

// lookPath finds the program in the helper's own PATH, if it sets one, and
// otherwise as exec.Command would.
func lookPath(program, path string) (string, error) {
	if path == "" || strings.ContainsRune(program, filepath.Separator) {
		return exec.LookPath(program)
	}
	for _, dir := range filepath.SplitList(path) {
		candidate := filepath.Join(dir, program)
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() && info.Mode()&0111 != 0 {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("%s: not found in the helper's PATH", program)
}

// serveHelper handles a container's request for a helper's credential.
func (s *Server) serveHelper(w http.ResponseWriter, r *http.Request, container, name string) {
	helper, ok := s.cfg.CredentialHelpers[name]
	if !ok {
		http.Error(w, "isodev egress proxy: no credential helper \""+name+"\" in egress_proxy.credential_helpers", http.StatusNotFound)
		return
	}
	reason, err := s.approve(container, name, helper)
	if err == nil {
		var out []byte
		if out, err = s.helperOutput(r.Context(), name, helper); err == nil {
			s.logf("credential helper %s: released to %s (%s)", name, container, reason)
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			_, _ = w.Write(out)
			return
		}
		// The command's error output stays on the host.
		s.logf("credential helper %s: %v", name, err)
		err = helperError{http.StatusBadGateway, "the helper command failed on the host; see the proxy's log"}
	}
	var refused helperError
	errors.As(err, &refused)
	if refused.status == http.StatusForbidden {
		s.logf("credential helper %s: refused for %s: %s", name, container, refused.msg)
	}
	http.Error(w, "isodev egress proxy: credential helper "+name+": "+refused.msg, refused.status)
}
