// Command trackerdb compiles a local DuckDuckGo Tracker Radar checkout into the
// compact tracker_db.json embedded by the tracker package.
//
// Usage: go run ./cmd/trackerdb <tracker-radar-dir> <out.json>
package main

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// radarFile is the subset of a Tracker Radar per-domain JSON file we read.
type radarFile struct {
	Domain string `json:"domain"`
	Owner  struct {
		Name        string `json:"name"`
		DisplayName string `json:"displayName"`
	} `json:"owner"`
	Prevalence     float64  `json:"prevalence"`
	Fingerprinting int      `json:"fingerprinting"` // 0..3 in the dataset
	Categories     []string `json:"categories"`
}

// entry mirrors tracker.entry (kept separate: this is a standalone tool).
type entry struct {
	Owner          string   `json:"owner"`
	Parent         string   `json:"parent"`
	Categories     []string `json:"categories"`
	Prevalence     float64  `json:"prevalence"`
	Fingerprinting bool     `json:"fingerprinting"`
}

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: trackerdb <tracker-radar-dir> <out.json>")
		os.Exit(2)
	}
	root, out := os.Args[1], os.Args[2]
	domainsDir := filepath.Join(root, "domains")

	compiled := map[string]entry{}
	err := filepath.WalkDir(domainsDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".json") {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var rf radarFile
		if err := json.Unmarshal(raw, &rf); err != nil {
			fmt.Fprintf(os.Stderr, "warning: skipping %s: %v\n", path, err)
			return nil
		}
		if rf.Domain == "" {
			return nil
		}
		owner := rf.Owner.DisplayName
		if owner == "" {
			owner = rf.Owner.Name
		}
		compiled[rf.Domain] = entry{
			Owner:          owner,
			Parent:         rf.Owner.Name,
			Categories:     rf.Categories,
			Prevalence:     rf.Prevalence,
			Fingerprinting: rf.Fingerprinting >= 1,
		}
		return nil
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "walk:", err)
		os.Exit(1)
	}

	if len(compiled) == 0 {
		fmt.Fprintln(os.Stderr, "error: compiled 0 entries — dataset empty or schema changed")
		os.Exit(1)
	}

	// Write to a temp file in the destination directory, then atomically rename,
	// so a failed/partial encode never leaves the embedded dataset truncated.
	tmp, err := os.CreateTemp(filepath.Dir(out), ".trackerdb-*.json")
	if err != nil {
		fmt.Fprintln(os.Stderr, "create temp:", err)
		os.Exit(1)
	}
	tmpName := tmp.Name()
	if err := json.NewEncoder(tmp).Encode(compiled); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		fmt.Fprintln(os.Stderr, "encode:", err)
		os.Exit(1)
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		fmt.Fprintln(os.Stderr, "close temp:", err)
		os.Exit(1)
	}
	if err := os.Rename(tmpName, out); err != nil {
		os.Remove(tmpName)
		fmt.Fprintln(os.Stderr, "rename:", err)
		os.Exit(1)
	}
	fmt.Printf("wrote %d entries to %s\n", len(compiled), out)
}
