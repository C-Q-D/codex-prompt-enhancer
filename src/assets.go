//go:build !bindings

package main

import "embed"

//go:embed all:frontend/dist
var managerAssets embed.FS

//go:embed frontend/injection/dist/codex.js
var injectionScript string
