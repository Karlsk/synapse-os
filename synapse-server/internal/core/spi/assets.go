package spi

import (
	"context"
	"io"

	"github.com/Karlsk/synapse-os/internal/core/model"
)

// FileStore abstracts byte-level object storage backends (local disk, S3/OSS/COS).
// OpenRange supports HTTP Range streaming (end < 0 reads to EOF).
type FileStore interface {
	Put(ctx context.Context, id, sourcePath, contentType string) error
	Open(ctx context.Context, id string) (io.ReadCloser, error)
	OpenRange(ctx context.Context, id string, start, end int64) (io.ReadCloser, int64, error)
	Delete(ctx context.Context, id string) error
	LocalPath(ctx context.Context, id string) (string, bool)
}

// FileStorage is an exact compile-time alias of FileStore.
type FileStorage = FileStore

// FileStoreField describes one configurable parameter for a FileStoreProvider.
type FileStoreField struct {
	Key         string
	Label       string
	Secret      bool
	Required    bool
	Placeholder string
	Locates     bool // true = location field requiring a new channel to keep old files readable
}

// FileStoreProvider constructs a FileStore from channel configuration (V1: local / s3).
type FileStoreProvider interface {
	Type() string
	Label() string
	Fields() []FileStoreField
	Open(ctx context.Context, cfg map[string]string) (FileStore, error)
}

// ProjectAccess exposes cross-module project visibility and resource recording.
type ProjectAccess interface {
	AgentsThroughProjects(ctx context.Context, userID string) ([]string, error)
	SharesProject(ctx context.Context, agentID, userID string) (bool, error)
	ProjectOfAgent(ctx context.Context, agentID string) (string, bool, error)
	Archived(ctx context.Context, agentID string) (bool, error)
	VisibleThroughProject(ctx context.Context, kind model.ProjectItemKind, itemID, userID string) (bool, error)
	ItemsInProject(ctx context.Context, projectID string, kind model.ProjectItemKind, userID string) ([]string, error)
	RecordTask(ctx context.Context, taskID, agentID string) error
	RecordFile(ctx context.Context, fileID, agentID, taskID string) error
}
