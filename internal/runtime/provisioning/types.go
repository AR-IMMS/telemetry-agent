package provisioning

import (
	"context"
	"io"
)

const (
	collectorVersion = "0.160.0"

	maxArtifactBytes       int64 = 256 << 20
	maxExpandedArchiveSize int64 = 512 << 20
)

// Artifact describes a pinned Collector archive and the binary it must contain.
type Artifact struct {
	Version      string
	OS           string
	Architecture string

	URL              string
	ArchiveName      string
	ArchiveFormat    string
	ArchiveSHA256    string
	ArchiveSizeBytes int64

	// BinaryPath is the expected relative path inside the archive.
	BinaryPath string
	BinaryName string
}

// Downloader writes a downloaded artifact to the supplied destination.
type Downloader interface {
	// Download retrieves url into dst while honoring ctx cancellation.
	Download(context.Context, string, io.Writer) error
}

// HTTPDownloader downloads artifacts over HTTP.
type HTTPDownloader struct{}
