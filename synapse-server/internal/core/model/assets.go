package model

import (
	"regexp"
	"strings"
	"time"
)

// ProjectStatus defines the lifecycle state of a collaborative project.
type ProjectStatus string

const (
	ProjectStatusActive   ProjectStatus = "ACTIVE"
	ProjectStatusArchived ProjectStatus = "ARCHIVED"
)

// ProjectItemKind classifies resources assigned to a project.
type ProjectItemKind string

const (
	ProjectItemAgent ProjectItemKind = "AGENT"
	ProjectItemTask  ProjectItemKind = "TASK"
	ProjectItemFile  ProjectItemKind = "FILE"
)

// Project represents a collaborative workspace scoping agents, tasks, and files.
type Project struct {
	ID          string
	Name        string
	Description string
	Owner       string
	Status      ProjectStatus
	CreatedAt   time.Time
	UpdatedAt   time.Time
	ArchivedAt  *time.Time
}

// ProjectMember records a user's membership in a Project.
type ProjectMember struct {
	ProjectID string
	Username  string // stores immutable app_user.id
	AddedBy   string
	Active    bool
	CreatedAt time.Time
	UpdatedAt time.Time
}

// WorkFileKind classifies a WorkFile for filtering and preview rendering.
type WorkFileKind string

const (
	WorkFileDocument WorkFileKind = "document"
	WorkFileImage    WorkFileKind = "image"
	WorkFileVideo    WorkFileKind = "video"
	WorkFileLink     WorkFileKind = "link"
	WorkFileOther    WorkFileKind = "other"
)

// WorkFileKindOf infers a WorkFileKind from filename's extension.
func WorkFileKindOf(filename string) WorkFileKind {
	n := strings.ToLower(strings.TrimSpace(filename))
	idx := strings.LastIndexByte(n, '.')
	if idx < 0 || idx == len(n)-1 {
		return WorkFileOther
	}
	switch n[idx+1:] {
	case "md", "markdown", "txt", "pdf", "doc", "docx", "ppt", "pptx", "xls", "xlsx", "csv", "json", "html", "htm":
		return WorkFileDocument
	case "png", "jpg", "jpeg", "gif", "webp", "svg", "bmp":
		return WorkFileImage
	case "mp4", "webm", "mov", "m4v":
		return WorkFileVideo
	default:
		return WorkFileOther
	}
}

// ParseWorkFileKind normalizes raw into a WorkFileKind, falling back to WorkFileOther.
func ParseWorkFileKind(raw string) WorkFileKind {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case string(WorkFileDocument):
		return WorkFileDocument
	case string(WorkFileImage):
		return WorkFileImage
	case string(WorkFileVideo):
		return WorkFileVideo
	case string(WorkFileLink):
		return WorkFileLink
	default:
		return WorkFileOther
	}
}

// WorkFile storage, origin, tag state, and tag limit constants.
const (
	WorkFileStorageInternal = "internal"
	WorkFileStorageLink     = "link"
	WorkFileOriginChat      = "chat"
	WorkFileOriginTask      = "task"
	WorkFileOriginDelivery  = "delivery"
	WorkFileOriginUpload    = "upload"
	TagStatePending         = ""
	TagStateAgent           = "agent"
	TagStateAuto            = "auto"
	TagStateUser            = "user"
	MaxWorkFileTags         = 5
	MaxWorkFileTagLen       = 20
)

// WorkFile indexes a file or shared link produced or uploaded inside Synapse-OS.
type WorkFile struct {
	ID        string
	Name      string
	Kind      WorkFileKind
	MimeType  string
	Size      int64
	Storage   string // internal | link | <channel>
	Location  string
	Owner     string
	AgentID   string
	TaskID    string
	Origin    string // chat | task | delivery | upload
	Deleted   bool
	CreatedAt time.Time
	UpdatedAt time.Time
	Tags      []string
	TagState  string // "" | agent | auto | user
}

var tagSplitRe = regexp.MustCompile(`[\s,，;；]+`)

// CleanWorkFileTags strips '#', normalizes whitespace and ASCII/CJK punctuation,
// truncates safely at MaxWorkFileTagLen Unicode runes, deduplicates case-insensitively,
// and caps the result at MaxWorkFileTags.
func CleanWorkFileTags(raw []string) []string {
	if len(raw) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, MaxWorkFileTags)
	out := make([]string, 0, MaxWorkFileTags)
	for _, t := range raw {
		c := strings.ReplaceAll(t, "#", "")
		c = strings.TrimSpace(tagSplitRe.ReplaceAllString(c, " "))
		if runes := []rune(c); len(runes) > MaxWorkFileTagLen {
			c = strings.TrimSpace(string(runes[:MaxWorkFileTagLen]))
		}
		if c == "" {
			continue
		}
		key := strings.ToLower(c)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, c)
		if len(out) == MaxWorkFileTags {
			break
		}
	}
	return out
}

// WithTags returns a copy of f with sanitized tags and tag state.
func (f WorkFile) WithTags(tags []string, state string) WorkFile {
	f.Tags = CleanWorkFileTags(tags)
	f.TagState = state
	return f
}

// WithContent returns a copy of f with updated content metadata and timestamp.
func (f WorkFile) WithContent(name string, kind WorkFileKind, mime string, size int64, now time.Time) WorkFile {
	f.Name = name
	f.Kind = kind
	f.MimeType = mime
	f.Size = size
	f.UpdatedAt = now
	return f
}

// WithStorage returns a copy of f relocated to another storage channel.
func (f WorkFile) WithStorage(storage string, now time.Time) WorkFile {
	f.Storage = storage
	f.UpdatedAt = now
	return f
}

// MarkDeleted returns a soft-deleted copy of f stamped with now.
func (f WorkFile) MarkDeleted(now time.Time) WorkFile {
	f.Deleted = true
	f.UpdatedAt = now
	return f
}

// FileFolder represents a personal virtual folder organizing an employee's files.
type FileFolder struct {
	ID        string
	Owner     string
	Name      string
	ParentID  string
	Deleted   bool
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Skill represents a reusable prompt/instruction skill scoped to personal, team, or company space.
type Skill struct {
	ID          string
	Name        string
	Description string
	Category    string
	Content     string
	Space       string // personal:<userId> | team:<path> | company
	Enabled     bool
	Deleted     bool
	CreatedBy   string
	UpdatedBy   string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// SkillDeletionStatus tracks confirmation state for a pending skill deletion card.
type SkillDeletionStatus string

const (
	SkillDeletionPending   SkillDeletionStatus = "PENDING"
	SkillDeletionConfirmed SkillDeletionStatus = "CONFIRMED"
	SkillDeletionCancelled SkillDeletionStatus = "CANCELLED"
)

// SkillDeletion records an interactive confirmation card for deleting a Skill.
type SkillDeletion struct {
	ID        string
	SkillID   string
	SkillName string
	AgentID   string
	Requester string
	SessionID string
	MessageID string
	Status    SkillDeletionStatus
	CreatedAt time.Time
	UpdatedAt time.Time
}
