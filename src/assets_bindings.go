//go:build bindings

package main

import "io/fs"

// Binding generation analyzes the Go source before Vite produces assets.
var managerAssets fs.FS
var injectionScript string
