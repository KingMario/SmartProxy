//go:build headless

package main

import (
	"flag"
	"log"
	"path/filepath"
)

func main() {
	dir := flag.String("state-dir", "", "Service data directory")
	flag.Parse()
	if !filepath.IsAbs(*dir) {
		log.Fatal("require absolute -state-dir")
	}
	if err := runPlatformService(*dir); err != nil {
		log.Fatal(err)
	}
}
