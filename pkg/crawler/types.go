package crawler

import (
	"context"
	"time"
)

type RawPost struct {
	ID          string    // Unique deterministic ID, e.g. "tg:channel:123" or "search:hash"
	SourceName  string    // e.g. "Telegram @lokerit" or "Search Engine"
	SourceURL   string    // Source post or page URL
	Text        string    // Combined text content & extracted anchor hrefs
	ImageURL    string    // Optional flyer image URL
	PublishedAt time.Time // Optional source publish timestamp for staleness filtering
}

type Source interface {
	Name() string
	Fetch(ctx context.Context) ([]RawPost, error)
}
