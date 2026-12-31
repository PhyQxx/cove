package process

import (
	"runtime"
	"strings"
)

// EnvKeyMatches follows the platform's environment variable case rules.
func EnvKeyMatches(key, name string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(key, name)
	}
	return key == name
}
