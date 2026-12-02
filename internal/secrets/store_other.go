//go:build !darwin

package secrets

import "github.com/jakubdyszkiewicz/isodev/internal/paths"

func platformStore() Store { return Files{Dir: paths.SecretsDir()} }
