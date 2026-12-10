package webui

import _ "embed"

//go:embed assets/index.html
var consoleHTML []byte

// ConsoleHTML returns the embedded single-file HTML console bundle served at
// /v0/resource/plugins/mistral/console.
func ConsoleHTML() []byte {
	return consoleHTML
}
