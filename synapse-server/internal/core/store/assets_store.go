package store

import (
	"context"

	"github.com/Karlsk/synapse-os/internal/core/model"
)

// ProjectStore persists collaborative projects and memberships (project, project_member).
type ProjectStore interface {
	Save(ctx context.Context, p model.Project) error
	Find(ctx context.Context, id string) (*model.Project, error)
	List(ctx context.Context) ([]model.Project, error)
	SaveMember(ctx context.Context, m model.ProjectMember) error
	Members(ctx context.Context, projectID string) ([]model.ProjectMember, error)
	ProjectsOf(ctx context.Context, userID string) ([]string, error)
}

// ProjectItemStore persists project-to-resource assignments (project_item).
type ProjectItemStore interface {
	Assign(ctx context.Context, kind model.ProjectItemKind, itemID, projectID string) error
	Unassign(ctx context.Context, kind model.ProjectItemKind, itemID string) error
	ProjectOf(ctx context.Context, kind model.ProjectItemKind, itemID string) (string, bool, error)
	Items(ctx context.Context, kind model.ProjectItemKind, projectID string) ([]string, error)
}

// WorkFileStore persists work files and message provenance links (work_file, work_file_ref).
type WorkFileStore interface {
	Save(ctx context.Context, f model.WorkFile) error
	Find(ctx context.Context, id string) (*model.WorkFile, error)
	ListFor(ctx context.Context, owner string, agentIDs []string) ([]model.WorkFile, error)
	Untagged(ctx context.Context, limit int) ([]model.WorkFile, error)
	Link(ctx context.Context, fileID, sessionID, messageID string) error
	Messages(ctx context.Context, fileIDs []string) (map[string][]string, error)
	CountByStorage(ctx context.Context) (map[string]int64, error)
}

// FileFolderStore persists personal virtual folders and file placements (file_folder, file_placement).
type FileFolderStore interface {
	Save(ctx context.Context, f model.FileFolder) error
	Find(ctx context.Context, id string) (*model.FileFolder, error)
	List(ctx context.Context, owner string) ([]model.FileFolder, error)
	Owners(ctx context.Context) ([]string, error)
	Placements(ctx context.Context, owner string) (map[string]string, error)
	Place(ctx context.Context, owner, fileID, folderID, by string) error
}

// SkillStore persists reusable skills and agent/task bindings (skill, skill_binding).
type SkillStore interface {
	List(ctx context.Context) ([]model.Skill, error)
	Find(ctx context.Context, id string) (*model.Skill, error)
	Save(ctx context.Context, s model.Skill) error
	Binding(ctx context.Context, ownerType, ownerID string) ([]string, bool, error) // false distinguishes missing row from explicit empty slice
	Bind(ctx context.Context, ownerType, ownerID string, skillIDs []string) error
}

// SkillDeletionStore persists skill deletion confirmation cards (skill_deletion).
type SkillDeletionStore interface {
	Save(ctx context.Context, d model.SkillDeletion) error
	Find(ctx context.Context, id string) (*model.SkillDeletion, error)
	ForAgent(ctx context.Context, agentID string) ([]model.SkillDeletion, error)
}
