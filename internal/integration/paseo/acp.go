package paseo

import (
	"bufio"
	"encoding/json"
	"io"
)

// acpCwdMethods are the ACP requests whose params carry the session's working
// directory.
var acpCwdMethods = map[string]bool{
	"session/new":    true,
	"session/load":   true,
	"session/resume": true,
	"session/fork":   true,
}

// rewriteACPCwd returns line with the cwd of an ACP session request replaced
// by cwd. Other lines, including ones that aren't JSON, are returned as is.
func rewriteACPCwd(line []byte, cwd string) []byte {
	var msg map[string]json.RawMessage
	if json.Unmarshal(line, &msg) != nil {
		return line
	}
	var method string
	if json.Unmarshal(msg["method"], &method) != nil || !acpCwdMethods[method] {
		return line
	}
	var params map[string]json.RawMessage
	if json.Unmarshal(msg["params"], &params) != nil || params == nil {
		return line
	}
	if _, ok := params["cwd"]; !ok {
		return line
	}
	params["cwd"], _ = json.Marshal(cwd)
	msg["params"], _ = json.Marshal(params)
	out, err := json.Marshal(msg)
	if err != nil {
		return line
	}
	if n := len(line); n > 0 && line[n-1] == '\n' {
		out = append(out, '\n')
	}
	return out
}

// probeInput copies in to the returned reader, pointing ACP sessions at cwd.
// The probe container mounts only the probe workspace, so the workspace path
// Paseo sends does not exist there.
func probeInput(in io.Reader, cwd string) io.ReadCloser {
	pr, pw := io.Pipe()
	go func() {
		r := bufio.NewReader(in)
		for {
			line, err := r.ReadBytes('\n')
			if len(line) > 0 {
				if _, werr := pw.Write(rewriteACPCwd(line, cwd)); werr != nil {
					return
				}
			}
			if err != nil {
				if err == io.EOF {
					err = nil
				}
				pw.CloseWithError(err)
				return
			}
		}
	}()
	return pr
}
