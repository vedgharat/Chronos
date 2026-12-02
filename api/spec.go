// Package spec embeds the public API description.
package spec

import _ "embed"

//go:embed openapi.yaml
var OpenAPI []byte
