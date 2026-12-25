package main

import (
	"io"
	"io/fs"
	"log"
	"os"
)

// handleLicenses handles the license command before any app startup.
func handleLicenses() bool {
	if len(os.Args) != 2 || os.Args[1] != "--licenses" {
		return false
	}

	var assets fs.FS = managerAssets
	if assets == nil {
		log.Fatal("License notices are available in the release build.")
	}
	notice, err := assets.Open("frontend/dist/licenses.txt")
	if err != nil {
		log.Fatalf("Cannot open license notices: %v. Build with src/build/release.ps1.", err)
	}
	defer notice.Close()

	if _, err := io.Copy(os.Stdout, notice); err != nil {
		log.Fatalf("Cannot print license notices: %v", err)
	}
	return true
}
