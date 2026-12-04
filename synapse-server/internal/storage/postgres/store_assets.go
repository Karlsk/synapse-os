package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/Karlsk/synapse-os/internal/core/model"
	"github.com/Karlsk/synapse-os/internal/core/store"
	"github.com/Karlsk/synapse-os/internal/infra/db"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	_ store.ProjectStore       = (*projectStore)(nil)
	_ store.ProjectItemStore   = (*projectItemStore)(nil)
	_ store.WorkFileStore      = (*workFileStore)(nil)
	_ store.FileFolderStore    = (*fileFolderStore)(nil)
	_ store.SkillStore         = (*skillStore)(nil)
	_ store.SkillDeletionStore = (*skillDeletionStore)(nil)
)

// ==================== 1. ProjectStore [TENANT] ====================

type projectStore struct {
	baseStore
}

// NewProjectStore constructs a tenant-scoped PostgreSQL ProjectStore.
func NewProjectStore(pool *pgxpool.Pool) store.ProjectStore {
	return &projectStore{baseStore: baseStore{pool: pool}}
}

func (s *projectStore) Save(ctx context.Context, p model.Project) error {
	cid, err := s.company(ctx)
	if err != nil {
		return err
	}
	status := p.Status
	if status == "" {
		status = model.ProjectStatusActive
	}
	_, err = s.q(ctx).Exec(ctx, `
		INSERT INTO project (
			company_id, id, name, description, owner, status,
			created_at, updated_at, archived_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		ON CONFLICT (company_id, id) DO UPDATE SET
			name        = EXCLUDED.name,
			description = EXCLUDED.description,
			owner       = EXCLUDED.owner,
			status      = EXCLUDED.status,
			updated_at  = EXCLUDED.updated_at,
			archived_at = EXCLUDED.archived_at`,
		cid, p.ID, p.Name, p.Description, p.Owner, string(status),
		utc(p.CreatedAt), utc(p.UpdatedAt), utcPtr(p.ArchivedAt),
	)
	return db.MapError("project.save", err)
}

func (s *projectStore) Find(ctx context.Context, id string) (*model.Project, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	row := s.q(ctx).QueryRow(ctx, `
		SELECT id, name, description, owner, status, created_at, updated_at, archived_at
		  FROM project
		 WHERE company_id = $1 AND id = $2`,
		cid, id,
	)
	p, err := scanProject(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, db.MapError("project.find", err)
	}
	return &p, nil
}

func (s *projectStore) List(ctx context.Context) ([]model.Project, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.q(ctx).Query(ctx, `
		SELECT id, name, description, owner, status, created_at, updated_at, archived_at
		  FROM project
		 WHERE company_id = $1
		 ORDER BY updated_at DESC`,
		cid,
	)
	if err != nil {
		return nil, db.MapError("project.list", err)
	}
	defer rows.Close()

	out := make([]model.Project, 0)
	for rows.Next() {
		p, err := scanProject(rows)
		if err != nil {
			return nil, db.MapError("project.list.scan", err)
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, db.MapError("project.list.rows", err)
	}
	return out, nil
}

func (s *projectStore) SaveMember(ctx context.Context, m model.ProjectMember) error {
	cid, err := s.company(ctx)
	if err != nil {
		return err
	}
	_, err = s.q(ctx).Exec(ctx, `
		INSERT INTO project_member (
			company_id, project_id, username, added_by, active, created_at, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (company_id, project_id, username) DO UPDATE SET
			added_by   = EXCLUDED.added_by,
			active     = EXCLUDED.active,
			updated_at = EXCLUDED.updated_at`,
		cid, m.ProjectID, m.Username, m.AddedBy, m.Active, utc(m.CreatedAt), utc(m.UpdatedAt),
	)
	return db.MapError("project_member.save", err)
}

func (s *projectStore) Members(ctx context.Context, projectID string) ([]model.ProjectMember, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.q(ctx).Query(ctx, `
		SELECT project_id, username, added_by, active, created_at, updated_at
		  FROM project_member
		 WHERE company_id = $1 AND project_id = $2 AND active = TRUE
		 ORDER BY created_at ASC`,
		cid, projectID,
	)
	if err != nil {
		return nil, db.MapError("project_member.list", err)
	}
	defer rows.Close()

	out := make([]model.ProjectMember, 0)
	for rows.Next() {
		var m model.ProjectMember
		if err := rows.Scan(&m.ProjectID, &m.Username, &m.AddedBy, &m.Active, &m.CreatedAt, &m.UpdatedAt); err != nil {
			return nil, db.MapError("project_member.list.scan", err)
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, db.MapError("project_member.list.rows", err)
	}
	return out, nil
}

func (s *projectStore) ProjectsOf(ctx context.Context, userID string) ([]string, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.q(ctx).Query(ctx, `
		SELECT project_id
		  FROM project_member
		 WHERE company_id = $1 AND username = $2 AND active = TRUE`,
		cid, userID,
	)
	if err != nil {
		return nil, db.MapError("project_member.projects_of", err)
	}
	defer rows.Close()

	out := make([]string, 0)
	for rows.Next() {
		var pid string
		if err := rows.Scan(&pid); err != nil {
			return nil, db.MapError("project_member.projects_of.scan", err)
		}
		out = append(out, pid)
	}
	if err := rows.Err(); err != nil {
		return nil, db.MapError("project_member.projects_of.rows", err)
	}
	return out, nil
}

func scanProject(row pgx.Row) (model.Project, error) {
	var (
		p      model.Project
		status string
	)
	if err := row.Scan(
		&p.ID, &p.Name, &p.Description, &p.Owner, &status,
		&p.CreatedAt, &p.UpdatedAt, &p.ArchivedAt,
	); err != nil {
		return model.Project{}, err
	}
	p.Status = model.ProjectStatus(status)
	return p, nil
}

// ==================== 2. ProjectItemStore [TENANT] ====================

type projectItemStore struct {
	baseStore
}

// NewProjectItemStore constructs a tenant-scoped PostgreSQL ProjectItemStore.
func NewProjectItemStore(pool *pgxpool.Pool) store.ProjectItemStore {
	return &projectItemStore{baseStore: baseStore{pool: pool}}
}

func (s *projectItemStore) Assign(ctx context.Context, kind model.ProjectItemKind, itemID, projectID string) error {
	cid, err := s.company(ctx)
	if err != nil {
		return err
	}
	_, err = s.q(ctx).Exec(ctx, `
		INSERT INTO project_item (company_id, kind, item_id, project_id, updated_at)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (company_id, kind, item_id) DO UPDATE SET
			project_id = EXCLUDED.project_id,
			updated_at = EXCLUDED.updated_at`,
		cid, string(kind), itemID, projectID, utc(time.Now()),
	)
	return db.MapError("project_item.assign", err)
}

func (s *projectItemStore) Unassign(ctx context.Context, kind model.ProjectItemKind, itemID string) error {
	cid, err := s.company(ctx)
	if err != nil {
		return err
	}
	_, err = s.q(ctx).Exec(ctx, `
		DELETE FROM project_item
		 WHERE company_id = $1 AND kind = $2 AND item_id = $3`,
		cid, string(kind), itemID,
	)
	return db.MapError("project_item.unassign", err)
}

func (s *projectItemStore) ProjectOf(ctx context.Context, kind model.ProjectItemKind, itemID string) (string, bool, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return "", false, err
	}
	var pid string
	err = s.q(ctx).QueryRow(ctx, `
		SELECT project_id
		  FROM project_item
		 WHERE company_id = $1 AND kind = $2 AND item_id = $3`,
		cid, string(kind), itemID,
	).Scan(&pid)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, db.MapError("project_item.project_of", err)
	}
	if pid == "" {
		return "", false, nil
	}
	return pid, true, nil
}

func (s *projectItemStore) Items(ctx context.Context, kind model.ProjectItemKind, projectID string) ([]string, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.q(ctx).Query(ctx, `
		SELECT item_id
		  FROM project_item
		 WHERE company_id = $1 AND project_id = $2 AND kind = $3
		 ORDER BY updated_at DESC`,
		cid, projectID, string(kind),
	)
	if err != nil {
		return nil, db.MapError("project_item.items", err)
	}
	defer rows.Close()

	out := make([]string, 0)
	for rows.Next() {
		var itemID string
		if err := rows.Scan(&itemID); err != nil {
			return nil, db.MapError("project_item.items.scan", err)
		}
		out = append(out, itemID)
	}
	if err := rows.Err(); err != nil {
		return nil, db.MapError("project_item.items.rows", err)
	}
	return out, nil
}

// ==================== 3. WorkFileStore [TENANT] ====================

type workFileStore struct {
	baseStore
}

// NewWorkFileStore constructs a tenant-scoped PostgreSQL WorkFileStore.
func NewWorkFileStore(pool *pgxpool.Pool) store.WorkFileStore {
	return &workFileStore{baseStore: baseStore{pool: pool}}
}

func (s *workFileStore) Save(ctx context.Context, f model.WorkFile) error {
	cid, err := s.company(ctx)
	if err != nil {
		return err
	}
	kind := f.Kind
	if kind == "" {
		kind = model.WorkFileOther
	}
	_, err = s.q(ctx).Exec(ctx, `
		INSERT INTO work_file (
			company_id, id, name, kind, mime_type, size, storage, location,
			owner, agent_id, task_id, origin, deleted, created_at, updated_at, tags, tag_state
		) VALUES (
			$1, $2, $3, $4, $5, $6, $7, $8,
			$9, $10, $11, $12, $13, $14, $15, $16, $17
		)
		ON CONFLICT (company_id, id) DO UPDATE SET
			name       = EXCLUDED.name,
			kind       = EXCLUDED.kind,
			mime_type  = EXCLUDED.mime_type,
			size       = EXCLUDED.size,
			storage    = EXCLUDED.storage,
			location   = EXCLUDED.location,
			owner      = EXCLUDED.owner,
			agent_id   = EXCLUDED.agent_id,
			task_id    = EXCLUDED.task_id,
			origin     = EXCLUDED.origin,
			deleted    = EXCLUDED.deleted,
			updated_at = EXCLUDED.updated_at,
			tags       = EXCLUDED.tags,
			tag_state  = EXCLUDED.tag_state`,
		cid, f.ID, f.Name, string(kind), f.MimeType, f.Size, f.Storage, f.Location,
		f.Owner, f.AgentID, f.TaskID, f.Origin, f.Deleted, utc(f.CreatedAt), utc(f.UpdatedAt),
		joinLines(f.Tags), f.TagState,
	)
	return db.MapError("work_file.save", err)
}

func (s *workFileStore) Find(ctx context.Context, id string) (*model.WorkFile, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	row := s.q(ctx).QueryRow(ctx, `
		SELECT id, name, kind, mime_type, size, storage, location, owner, agent_id,
		       task_id, origin, deleted, created_at, updated_at, tags, tag_state
		  FROM work_file
		 WHERE company_id = $1 AND id = $2`,
		cid, id,
	)
	f, err := scanWorkFile(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, db.MapError("work_file.find", err)
	}
	return &f, nil
}

// ListFor returns live files owned by owner (when owner != "") or created by any agent in agentIDs.
// Empty owner mirrors Java's null owner contract (WorkFileStore.java:L20-L21) by listing only agentIDs' files.
func (s *workFileStore) ListFor(ctx context.Context, owner string, agentIDs []string) ([]model.WorkFile, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	// Strip empty strings from agentIDs so a caller passing []string{""} can never
	// accidentally match all human-uploaded files (which store agent_id = '').
	filtered := make([]string, 0, len(agentIDs))
	for _, aid := range agentIDs {
		if aid != "" {
			filtered = append(filtered, aid)
		}
	}
	if owner == "" && len(filtered) == 0 {
		return []model.WorkFile{}, nil
	}
	rows, err := s.q(ctx).Query(ctx, `
		SELECT id, name, kind, mime_type, size, storage, location, owner, agent_id,
		       task_id, origin, deleted, created_at, updated_at, tags, tag_state
		  FROM work_file
		 WHERE company_id = $1
		   AND deleted = FALSE
		   AND (($2 <> '' AND owner = $2) OR (agent_id <> '' AND agent_id = ANY($3::text[])))
		 ORDER BY updated_at DESC`,
		cid, owner, filtered,
	)
	if err != nil {
		return nil, db.MapError("work_file.list_for", err)
	}
	defer rows.Close()
	return scanWorkFiles(rows)
}

func (s *workFileStore) Untagged(ctx context.Context, limit int) ([]model.WorkFile, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	limit = clampLimit(limit, 1, 500)
	rows, err := s.q(ctx).Query(ctx, `
		SELECT id, name, kind, mime_type, size, storage, location, owner, agent_id,
		       task_id, origin, deleted, created_at, updated_at, tags, tag_state
		  FROM work_file
		 WHERE company_id = $1 AND deleted = FALSE AND tag_state = ''
		 ORDER BY created_at ASC
		 LIMIT $2`,
		cid, limit,
	)
	if err != nil {
		return nil, db.MapError("work_file.untagged", err)
	}
	defer rows.Close()
	return scanWorkFiles(rows)
}

// Link uses atomic ON CONFLICT DO NOTHING so concurrent calls for the same (file_id, message_id)
// never race and always preserve the first provenance timestamp.
func (s *workFileStore) Link(ctx context.Context, fileID, sessionID, messageID string) error {
	cid, err := s.company(ctx)
	if err != nil {
		return err
	}
	_, err = s.q(ctx).Exec(ctx, `
		INSERT INTO work_file_ref (company_id, file_id, session_id, message_id, created_at)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (company_id, file_id, message_id) DO NOTHING`,
		cid, fileID, sessionID, messageID, utc(time.Now()),
	)
	return db.MapError("work_file_ref.link", err)
}

func (s *workFileStore) Messages(ctx context.Context, fileIDs []string) (map[string][]string, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string][]string)
	if len(fileIDs) == 0 {
		return out, nil
	}
	rows, err := s.q(ctx).Query(ctx, `
		SELECT file_id, message_id
		  FROM work_file_ref
		 WHERE company_id = $1 AND file_id = ANY($2::text[])
		 ORDER BY created_at ASC`,
		cid, fileIDs,
	)
	if err != nil {
		return nil, db.MapError("work_file_ref.messages", err)
	}
	defer rows.Close()

	for rows.Next() {
		var fid, mid string
		if err := rows.Scan(&fid, &mid); err != nil {
			return nil, db.MapError("work_file_ref.messages.scan", err)
		}
		out[fid] = append(out[fid], mid)
	}
	if err := rows.Err(); err != nil {
		return nil, db.MapError("work_file_ref.messages.rows", err)
	}
	return out, nil
}

func (s *workFileStore) CountByStorage(ctx context.Context) (map[string]int64, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.q(ctx).Query(ctx, `
		SELECT storage, COUNT(*)
		  FROM work_file
		 WHERE company_id = $1 AND deleted = FALSE
		 GROUP BY storage`,
		cid,
	)
	if err != nil {
		return nil, db.MapError("work_file.count_by_storage", err)
	}
	defer rows.Close()

	out := make(map[string]int64)
	for rows.Next() {
		var storage string
		var n int64
		if err := rows.Scan(&storage, &n); err != nil {
			return nil, db.MapError("work_file.count_by_storage.scan", err)
		}
		out[storage] = n
	}
	if err := rows.Err(); err != nil {
		return nil, db.MapError("work_file.count_by_storage.rows", err)
	}
	return out, nil
}

func scanWorkFile(row pgx.Row) (model.WorkFile, error) {
	var (
		f    model.WorkFile
		kind string
		tags string
	)
	if err := row.Scan(
		&f.ID, &f.Name, &kind, &f.MimeType, &f.Size, &f.Storage, &f.Location,
		&f.Owner, &f.AgentID, &f.TaskID, &f.Origin, &f.Deleted,
		&f.CreatedAt, &f.UpdatedAt, &tags, &f.TagState,
	); err != nil {
		return model.WorkFile{}, err
	}
	f.Kind = model.ParseWorkFileKind(kind)
	f.Tags = splitLines(tags)
	return f, nil
}

func scanWorkFiles(rows pgx.Rows) ([]model.WorkFile, error) {
	out := make([]model.WorkFile, 0)
	for rows.Next() {
		f, err := scanWorkFile(rows)
		if err != nil {
			return nil, db.MapError("work_file.scan", err)
		}
		out = append(out, f)
	}
	if err := rows.Err(); err != nil {
		return nil, db.MapError("work_file.rows", err)
	}
	return out, nil
}

// ==================== 4. FileFolderStore [TENANT] ====================

type fileFolderStore struct {
	baseStore
}

// NewFileFolderStore constructs a tenant-scoped PostgreSQL FileFolderStore.
func NewFileFolderStore(pool *pgxpool.Pool) store.FileFolderStore {
	return &fileFolderStore{baseStore: baseStore{pool: pool}}
}

func (s *fileFolderStore) Save(ctx context.Context, f model.FileFolder) error {
	cid, err := s.company(ctx)
	if err != nil {
		return err
	}
	_, err = s.q(ctx).Exec(ctx, `
		INSERT INTO file_folder (
			company_id, id, owner, name, parent_id, deleted, created_at, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (company_id, id) DO UPDATE SET
			owner      = EXCLUDED.owner,
			name       = EXCLUDED.name,
			parent_id  = EXCLUDED.parent_id,
			deleted    = EXCLUDED.deleted,
			updated_at = EXCLUDED.updated_at`,
		cid, f.ID, f.Owner, f.Name, f.ParentID, f.Deleted, utc(f.CreatedAt), utc(f.UpdatedAt),
	)
	return db.MapError("file_folder.save", err)
}

func (s *fileFolderStore) Find(ctx context.Context, id string) (*model.FileFolder, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	var f model.FileFolder
	err = s.q(ctx).QueryRow(ctx, `
		SELECT id, owner, name, parent_id, deleted, created_at, updated_at
		  FROM file_folder
		 WHERE company_id = $1 AND id = $2 AND deleted = FALSE`,
		cid, id,
	).Scan(&f.ID, &f.Owner, &f.Name, &f.ParentID, &f.Deleted, &f.CreatedAt, &f.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, db.MapError("file_folder.find", err)
	}
	return &f, nil
}

func (s *fileFolderStore) List(ctx context.Context, owner string) ([]model.FileFolder, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.q(ctx).Query(ctx, `
		SELECT id, owner, name, parent_id, deleted, created_at, updated_at
		  FROM file_folder
		 WHERE company_id = $1 AND owner = $2 AND deleted = FALSE
		 ORDER BY name ASC`,
		cid, owner,
	)
	if err != nil {
		return nil, db.MapError("file_folder.list", err)
	}
	defer rows.Close()

	out := make([]model.FileFolder, 0)
	for rows.Next() {
		var f model.FileFolder
		if err := rows.Scan(&f.ID, &f.Owner, &f.Name, &f.ParentID, &f.Deleted, &f.CreatedAt, &f.UpdatedAt); err != nil {
			return nil, db.MapError("file_folder.list.scan", err)
		}
		out = append(out, f)
	}
	if err := rows.Err(); err != nil {
		return nil, db.MapError("file_folder.list.rows", err)
	}
	return out, nil
}

func (s *fileFolderStore) Owners(ctx context.Context) ([]string, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.q(ctx).Query(ctx, `
		SELECT DISTINCT owner
		  FROM file_folder
		 WHERE company_id = $1 AND deleted = FALSE`,
		cid,
	)
	if err != nil {
		return nil, db.MapError("file_folder.owners", err)
	}
	defer rows.Close()

	out := make([]string, 0)
	for rows.Next() {
		var owner string
		if err := rows.Scan(&owner); err != nil {
			return nil, db.MapError("file_folder.owners.scan", err)
		}
		out = append(out, owner)
	}
	if err := rows.Err(); err != nil {
		return nil, db.MapError("file_folder.owners.rows", err)
	}
	return out, nil
}

func (s *fileFolderStore) Placements(ctx context.Context, owner string) (map[string]string, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.q(ctx).Query(ctx, `
		SELECT file_id, folder_id
		  FROM file_placement
		 WHERE company_id = $1 AND owner = $2`,
		cid, owner,
	)
	if err != nil {
		return nil, db.MapError("file_placement.list", err)
	}
	defer rows.Close()

	out := make(map[string]string)
	for rows.Next() {
		var fid, folderID string
		if err := rows.Scan(&fid, &folderID); err != nil {
			return nil, db.MapError("file_placement.list.scan", err)
		}
		out[fid] = folderID
	}
	if err := rows.Err(); err != nil {
		return nil, db.MapError("file_placement.list.rows", err)
	}
	return out, nil
}

func (s *fileFolderStore) Place(ctx context.Context, owner, fileID, folderID, by string) error {
	cid, err := s.company(ctx)
	if err != nil {
		return err
	}
	_, err = s.q(ctx).Exec(ctx, `
		INSERT INTO file_placement (company_id, owner, file_id, folder_id, placed_by, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (company_id, owner, file_id) DO UPDATE SET
			folder_id  = EXCLUDED.folder_id,
			placed_by  = EXCLUDED.placed_by,
			updated_at = EXCLUDED.updated_at`,
		cid, owner, fileID, folderID, by, utc(time.Now()),
	)
	return db.MapError("file_placement.place", err)
}

// ==================== 5. SkillStore [TENANT] ====================

type skillStore struct {
	baseStore
}

// NewSkillStore constructs a tenant-scoped PostgreSQL SkillStore.
func NewSkillStore(pool *pgxpool.Pool) store.SkillStore {
	return &skillStore{baseStore: baseStore{pool: pool}}
}

func (s *skillStore) List(ctx context.Context) ([]model.Skill, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.q(ctx).Query(ctx, `
		SELECT id, name, description, category, content, space,
		       enabled, deleted, created_by, updated_by, created_at, updated_at
		  FROM skill
		 WHERE company_id = $1
		 ORDER BY name ASC`,
		cid,
	)
	if err != nil {
		return nil, db.MapError("skill.list", err)
	}
	defer rows.Close()

	out := make([]model.Skill, 0)
	for rows.Next() {
		sk, err := scanSkill(rows)
		if err != nil {
			return nil, db.MapError("skill.list.scan", err)
		}
		out = append(out, sk)
	}
	if err := rows.Err(); err != nil {
		return nil, db.MapError("skill.list.rows", err)
	}
	return out, nil
}

func (s *skillStore) Find(ctx context.Context, id string) (*model.Skill, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	row := s.q(ctx).QueryRow(ctx, `
		SELECT id, name, description, category, content, space,
		       enabled, deleted, created_by, updated_by, created_at, updated_at
		  FROM skill
		 WHERE company_id = $1 AND id = $2`,
		cid, id,
	)
	sk, err := scanSkill(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, db.MapError("skill.find", err)
	}
	return &sk, nil
}

func (s *skillStore) Save(ctx context.Context, sk model.Skill) error {
	cid, err := s.company(ctx)
	if err != nil {
		return err
	}
	_, err = s.q(ctx).Exec(ctx, `
		INSERT INTO skill (
			company_id, id, name, description, category, content, space,
			enabled, deleted, created_by, updated_by, created_at, updated_at
		) VALUES (
			$1, $2, $3, $4, $5, $6, $7,
			$8, $9, $10, $11, $12, $13
		)
		ON CONFLICT (company_id, id) DO UPDATE SET
			name        = EXCLUDED.name,
			description = EXCLUDED.description,
			category    = EXCLUDED.category,
			content     = EXCLUDED.content,
			space       = EXCLUDED.space,
			enabled     = EXCLUDED.enabled,
			deleted     = EXCLUDED.deleted,
			updated_by  = EXCLUDED.updated_by,
			updated_at  = EXCLUDED.updated_at`,
		cid, sk.ID, sk.Name, sk.Description, sk.Category, sk.Content, sk.Space,
		sk.Enabled, sk.Deleted, sk.CreatedBy, sk.UpdatedBy, utc(sk.CreatedAt), utc(sk.UpdatedAt),
	)
	return db.MapError("skill.save", err)
}

// Binding distinguishes three states:
// 1. Missing row -> (nil, false, nil)
// 2. Present row with empty skill_ids -> ([]string{}, true, nil)
// 3. Present row with IDs -> (ordered IDs, true, nil)
func (s *skillStore) Binding(ctx context.Context, ownerType, ownerID string) ([]string, bool, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, false, err
	}
	var csv string
	err = s.q(ctx).QueryRow(ctx, `
		SELECT skill_ids
		  FROM skill_binding
		 WHERE company_id = $1 AND owner_type = $2 AND owner_id = $3`,
		cid, ownerType, ownerID,
	).Scan(&csv)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, db.MapError("skill_binding.get", err)
	}
	return splitCSV(csv), true, nil
}

func (s *skillStore) Bind(ctx context.Context, ownerType, ownerID string, skillIDs []string) error {
	cid, err := s.company(ctx)
	if err != nil {
		return err
	}
	_, err = s.q(ctx).Exec(ctx, `
		INSERT INTO skill_binding (company_id, owner_type, owner_id, skill_ids, updated_at)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (company_id, owner_type, owner_id) DO UPDATE SET
			skill_ids  = EXCLUDED.skill_ids,
			updated_at = EXCLUDED.updated_at`,
		cid, ownerType, ownerID, joinCSV(skillIDs), utc(time.Now()),
	)
	return db.MapError("skill_binding.bind", err)
}

func scanSkill(row pgx.Row) (model.Skill, error) {
	var sk model.Skill
	if err := row.Scan(
		&sk.ID, &sk.Name, &sk.Description, &sk.Category, &sk.Content, &sk.Space,
		&sk.Enabled, &sk.Deleted, &sk.CreatedBy, &sk.UpdatedBy, &sk.CreatedAt, &sk.UpdatedAt,
	); err != nil {
		return model.Skill{}, err
	}
	return sk, nil
}

// ==================== 6. SkillDeletionStore [TENANT] ====================

type skillDeletionStore struct {
	baseStore
}

// NewSkillDeletionStore constructs a tenant-scoped PostgreSQL SkillDeletionStore.
func NewSkillDeletionStore(pool *pgxpool.Pool) store.SkillDeletionStore {
	return &skillDeletionStore{baseStore: baseStore{pool: pool}}
}

func (s *skillDeletionStore) Save(ctx context.Context, d model.SkillDeletion) error {
	cid, err := s.company(ctx)
	if err != nil {
		return err
	}
	status := d.Status
	if status == "" {
		status = model.SkillDeletionPending
	}
	_, err = s.q(ctx).Exec(ctx, `
		INSERT INTO skill_deletion (
			company_id, id, skill_id, skill_name, agent_id, requester,
			session_id, message_id, status, created_at, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		ON CONFLICT (company_id, id) DO UPDATE SET
			skill_id   = EXCLUDED.skill_id,
			skill_name = EXCLUDED.skill_name,
			agent_id   = EXCLUDED.agent_id,
			requester  = EXCLUDED.requester,
			session_id = EXCLUDED.session_id,
			message_id = EXCLUDED.message_id,
			status     = EXCLUDED.status,
			updated_at = EXCLUDED.updated_at`,
		cid, d.ID, d.SkillID, d.SkillName, d.AgentID, d.Requester,
		d.SessionID, d.MessageID, string(status), utc(d.CreatedAt), utc(d.UpdatedAt),
	)
	return db.MapError("skill_deletion.save", err)
}

func (s *skillDeletionStore) Find(ctx context.Context, id string) (*model.SkillDeletion, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	row := s.q(ctx).QueryRow(ctx, `
		SELECT id, skill_id, skill_name, agent_id, requester,
		       session_id, message_id, status, created_at, updated_at
		  FROM skill_deletion
		 WHERE company_id = $1 AND id = $2`,
		cid, id,
	)
	d, err := scanSkillDeletion(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, db.MapError("skill_deletion.find", err)
	}
	return &d, nil
}

func (s *skillDeletionStore) ForAgent(ctx context.Context, agentID string) ([]model.SkillDeletion, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.q(ctx).Query(ctx, `
		SELECT id, skill_id, skill_name, agent_id, requester,
		       session_id, message_id, status, created_at, updated_at
		  FROM skill_deletion
		 WHERE company_id = $1 AND agent_id = $2
		 ORDER BY created_at DESC`,
		cid, agentID,
	)
	if err != nil {
		return nil, db.MapError("skill_deletion.for_agent", err)
	}
	defer rows.Close()

	out := make([]model.SkillDeletion, 0)
	for rows.Next() {
		d, err := scanSkillDeletion(rows)
		if err != nil {
			return nil, db.MapError("skill_deletion.for_agent.scan", err)
		}
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		return nil, db.MapError("skill_deletion.for_agent.rows", err)
	}
	return out, nil
}

func scanSkillDeletion(row pgx.Row) (model.SkillDeletion, error) {
	var (
		d      model.SkillDeletion
		status string
	)
	if err := row.Scan(
		&d.ID, &d.SkillID, &d.SkillName, &d.AgentID, &d.Requester,
		&d.SessionID, &d.MessageID, &status, &d.CreatedAt, &d.UpdatedAt,
	); err != nil {
		return model.SkillDeletion{}, err
	}
	d.Status = model.SkillDeletionStatus(status)
	return d, nil
}
