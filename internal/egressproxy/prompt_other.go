//go:build !darwin

package egressproxy

func promptUser(PromptRequest) (Decision, error) { return Deny, ErrPromptUnsupported }
