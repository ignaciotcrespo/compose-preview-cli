//go:build ignore

// Start the real web viewer without opening a desktop browser. Used only by
// capture_readme.mjs; the normal CLI still opens the browser with --web.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/ignaciotcrespo/compose-preview-cli/internal/server"
)

func main() {
	binary := flag.String("binary", "", "compose-preview executable")
	project := flag.String("project", "", "sample Gradle project")
	work := flag.String("work", "", "isolated screenshot session directory")
	flag.Parse()
	if *binary == "" || *project == "" || *work == "" {
		fmt.Fprintln(os.Stderr, "binary, project and work are required")
		os.Exit(1)
	}
	// A fresh cache makes the screenshots prove an actual render, without
	// reading or clearing the user's normal saved previews.
	os.Setenv("COMPOSE_PREVIEW_CACHE_DIR", filepath.Join(*work, "cache"))
	srv := server.New(0, *binary, *project, server.Options{
		SharedDir:    filepath.Join(*work, "viewer"),
		Args:         []string{"--target", ":app@debug", "--renderer", "auto", "--graphics", "none"},
		PollInterval: 50 * time.Millisecond,
	})
	if _, err := srv.Start(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer srv.Stop()
	json.NewEncoder(os.Stdout).Encode(map[string]string{"url": srv.URL()})
	done := make(chan os.Signal, 1)
	signal.Notify(done, os.Interrupt, syscall.SIGTERM)
	<-done
}
