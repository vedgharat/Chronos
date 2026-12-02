// Package fixtures embeds the synthetic demo inputs used by both the CLI and
// the demo server allowlist.
package fixtures

import (
	"crypto/sha256"
	"embed"
)

//go:embed 0*.json
var Files embed.FS

func Names() []string {
	return []string{"01-base-config.json", "02-cloudtrail.json", "03-late-config.json",
		"04-conflict-config.json", "05-recorder-stopped.json", "06-recorder-resumed.json"}
}

func Allowlist() (map[[32]byte]bool, error) {
	allow := make(map[[32]byte]bool)
	for _, name := range Names() {
		data, err := Files.ReadFile(name)
		if err != nil {
			return nil, err
		}
		allow[sha256.Sum256(data)] = true
	}
	return allow, nil
}
