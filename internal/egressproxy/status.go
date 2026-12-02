package egressproxy

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Base URLs of the APIs that the status commands check tokens against. Tests
// replace them.
var (
	githubAPI    = "https://api.github.com"
	anthropicAPI = "https://api.anthropic.com"
	chatgptAPI   = "https://chatgpt.com/backend-api"
)

var statusClient = &http.Client{Timeout: 30 * time.Second}

// Status is the result of checking a stored credential with its service.
type Status struct {
	// Valid reports whether the service accepted the credential.
	Valid bool `json:"valid"`
	// Detail describes the account, or why the credential was refused.
	Detail string `json:"detail"`
	// Expires is when the credential expires, if the service says so.
	Expires string `json:"expires,omitempty"`
}

func statusRequest(ctx context.Context, url string, headers map[string]string) (*http.Response, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("User-Agent", "isodev")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := statusClient.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return resp, body, err
}

// refusal summarizes an error response without repeating a long body.
func refusal(resp *http.Response, body []byte) string {
	var parsed struct {
		Message string `json:"message"`
		Error   struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = json.Unmarshal(body, &parsed)
	for _, m := range []string{parsed.Message, parsed.Error.Message} {
		if m != "" {
			return resp.Status + ": " + m
		}
	}
	return resp.Status
}

// CheckGitHub asks the GitHub API who the token belongs to.
func CheckGitHub(ctx context.Context, token string) (Status, error) {
	headers := map[string]string{"Authorization": "Bearer " + token, "Accept": "application/vnd.github+json"}
	resp, body, err := statusRequest(ctx, githubAPI+"/user", headers)
	if err != nil {
		return Status{}, err
	}
	expires := resp.Header.Get("GitHub-Authentication-Token-Expiration")
	if resp.StatusCode == http.StatusOK {
		var user struct {
			Login string `json:"login"`
		}
		_ = json.Unmarshal(body, &user)
		detail := "logged in as " + user.Login
		if scopes := resp.Header.Get("X-OAuth-Scopes"); scopes != "" {
			detail += " with scopes " + scopes
		}
		return Status{Valid: true, Detail: detail, Expires: expires}, nil
	}
	if resp.StatusCode == http.StatusUnauthorized {
		return Status{Detail: refusal(resp, body)}, nil
	}
	// Tokens that don't belong to a user, such as GitHub App installation
	// tokens, can't read /user.
	resp, body, err = statusRequest(ctx, githubAPI+"/rate_limit", headers)
	if err != nil {
		return Status{}, err
	}
	if resp.StatusCode == http.StatusOK {
		return Status{Valid: true, Detail: "accepted by GitHub; the token doesn't belong to a user", Expires: expires}, nil
	}
	return Status{Detail: refusal(resp, body)}, nil
}

// CheckClaude asks the Claude API whether it accepts the subscription token.
func CheckClaude(ctx context.Context, token string) (Status, error) {
	resp, body, err := statusRequest(ctx, anthropicAPI+"/v1/models?limit=1", map[string]string{
		"Authorization":     "Bearer " + token,
		"anthropic-version": "2023-06-01",
		"anthropic-beta":    "oauth-2025-04-20",
	})
	if err != nil {
		return Status{}, err
	}
	if resp.StatusCode == http.StatusOK {
		return Status{Valid: true, Detail: "accepted by the Claude API"}, nil
	}
	return Status{Detail: refusal(resp, body)}, nil
}

// CheckCodex describes the stored Codex login and, unless its access token
// has expired, asks ChatGPT whether it accepts it. An expired token isn't
// refreshed here: the refresh token is single-use, and the running proxy may
// be using it.
func CheckCodex(ctx context.Context, auth CodexAuth) (Status, error) {
	var account []string
	email, plan := auth.Describe()
	if email != "" {
		account = append(account, email)
	}
	if plan != "" {
		account = append(account, plan+" plan")
	}
	who := strings.Join(account, ", ")
	if who == "" {
		who = "ChatGPT login"
	}
	st := Status{}
	if exp := auth.Expiry(); !exp.IsZero() {
		st.Expires = exp.UTC().Format(time.RFC3339)
		if time.Until(exp) <= 0 {
			st.Valid, st.Detail = true, who+"; the access token has expired and the proxy refreshes it on the next request"
			return st, nil
		}
	}
	headers := map[string]string{"Authorization": "Bearer " + auth.Tokens.AccessToken}
	if id := auth.AccountID(); id != "" {
		headers["ChatGPT-Account-Id"] = id
	}
	resp, body, err := statusRequest(ctx, chatgptAPI+"/wham/usage", headers)
	if err != nil {
		return Status{}, err
	}
	if resp.StatusCode == http.StatusOK {
		st.Valid, st.Detail = true, who+"; accepted by ChatGPT"
		return st, nil
	}
	st.Detail = fmt.Sprintf("%s; refused by ChatGPT: %s", who, refusal(resp, body))
	return st, nil
}
