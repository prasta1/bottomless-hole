package tracker

import (
	_ "embed"
	"log/slog"
)

//go:embed tracker_db.json
var embeddedDB []byte

// Default builds the Classifier from the dataset compiled into the binary. If the
// embedded data can't be parsed, it logs and returns an empty (disabled)
// classifier so the daemon still runs and simply shows no attribution.
func Default() *Classifier {
	c, err := NewFromJSON(embeddedDB)
	if err != nil {
		slog.Warn("tracker dataset failed to parse; attribution disabled", "err", err)
		return &Classifier{}
	}
	return c
}
