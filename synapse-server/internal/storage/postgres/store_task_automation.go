package postgres

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Karlsk/synapse-os/internal/core/model"
	"github.com/Karlsk/synapse-os/internal/core/store"
	"github.com/Karlsk/synapse-os/internal/infra/db"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"
)

var (
	_ store.TaskStore         = (*taskStore)(nil)
	_ store.TaskPhaseStore    = (*taskPhaseStore)(nil)
	_ store.TaskRunStateStore = (*taskRunStateStore)(nil)
	_ store.TaskAgentStore    = (*taskAgentStore)(nil)
	_ store.TaskLinkStore     = (*taskLinkStore)(nil)
	_ store.TaskTagStore      = (*taskTagStore)(nil)
	_ store.AutomationStore   = (*automationStore)(nil)
)

// ==================== 8. TaskStore [TENANT] ====================

type taskStore struct {
	baseStore
}

// NewTaskStore constructs a tenant-scoped PostgreSQL TaskStore.
func NewTaskStore(pool *pgxpool.Pool) store.TaskStore {
	return &taskStore{baseStore: baseStore{pool: pool}}
}

func (s *taskStore) ListTasks(ctx context.Context) ([]model.Task, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.q(ctx).Query(ctx, `
		SELECT id, title, brief, source, repo, branch, flow, status, progress,
		       spend::text, model, agent_type, workspace_dir, created_by, error,
		       created_at, started_at, finished_at, updated_at
		  FROM task
		 WHERE company_id = $1
		 ORDER BY created_at DESC`,
		cid,
	)
	if err != nil {
		return nil, db.MapError("task.list", err)
	}
	defer rows.Close()

	out := make([]model.Task, 0)
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, db.MapError("task.list.rows", err)
	}
	return out, nil
}

func (s *taskStore) FindTask(ctx context.Context, id string) (*model.Task, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	row := s.q(ctx).QueryRow(ctx, `
		SELECT id, title, brief, source, repo, branch, flow, status, progress,
		       spend::text, model, agent_type, workspace_dir, created_by, error,
		       created_at, started_at, finished_at, updated_at
		  FROM task
		 WHERE company_id = $1 AND id = $2`,
		cid, id,
	)
	t, err := scanTask(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &t, nil
}

func (s *taskStore) Save(ctx context.Context, t model.Task) (*model.Task, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	if t.Flow == "" {
		t.Flow = model.TaskKindGeneral
	}
	if t.Status == "" {
		t.Status = model.TaskStatusPending
	}
	if t.AgentType == "" {
		t.AgentType = model.AgentTypeClaude
	}
	t.CreatedAt = utc(t.CreatedAt)
	t.StartedAt = utcPtr(t.StartedAt)
	t.FinishedAt = utcPtr(t.FinishedAt)
	t.UpdatedAt = utc(t.UpdatedAt)

	_, err = s.q(ctx).Exec(ctx, `
		INSERT INTO task (
			company_id, id, title, brief, source, repo, branch, flow, status, progress,
			spend, model, agent_type, workspace_dir, created_by, error,
			created_at, started_at, finished_at, updated_at
		) VALUES (
			$1, $2, $3, $4, $5, $6, $7, $8, $9, $10,
			$11, $12, $13, $14, $15, $16,
			$17, $18, $19, $20
		)
		ON CONFLICT (company_id, id) DO UPDATE SET
			title         = EXCLUDED.title,
			brief         = EXCLUDED.brief,
			source        = EXCLUDED.source,
			repo          = EXCLUDED.repo,
			branch        = EXCLUDED.branch,
			flow          = EXCLUDED.flow,
			status        = EXCLUDED.status,
			progress      = EXCLUDED.progress,
			spend         = EXCLUDED.spend,
			model         = EXCLUDED.model,
			agent_type    = EXCLUDED.agent_type,
			workspace_dir = EXCLUDED.workspace_dir,
			created_by    = EXCLUDED.created_by,
			error         = EXCLUDED.error,
			started_at    = EXCLUDED.started_at,
			finished_at   = EXCLUDED.finished_at,
			updated_at    = EXCLUDED.updated_at`,
		cid, t.ID, t.Title, t.Brief, string(t.Source), t.Repo, t.Branch, string(t.Flow), string(t.Status), t.Progress,
		t.Spend.StringFixed(6), t.Model, string(t.AgentType), t.WorkspaceDir, t.CreatedBy, t.Error,
		t.CreatedAt, t.StartedAt, t.FinishedAt, t.UpdatedAt,
	)
	if err != nil {
		return nil, db.MapError("task.save", err)
	}
	return &t, nil
}

func (s *taskStore) Delete(ctx context.Context, id string) error {
	cid, err := s.company(ctx)
	if err != nil {
		return err
	}
	_, err = s.q(ctx).Exec(ctx, `
		DELETE FROM task
		 WHERE company_id = $1 AND id = $2`,
		cid, id,
	)
	return db.MapError("task.delete", err)
}

func scanTask(row pgx.Row) (model.Task, error) {
	var (
		t         model.Task
		source    string
		flow      string
		status    string
		spendStr  string
		agentType string
	)
	if err := row.Scan(
		&t.ID, &t.Title, &t.Brief, &source, &t.Repo, &t.Branch, &flow, &status, &t.Progress,
		&spendStr, &t.Model, &agentType, &t.WorkspaceDir, &t.CreatedBy, &t.Error,
		&t.CreatedAt, &t.StartedAt, &t.FinishedAt, &t.UpdatedAt,
	); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return model.Task{}, err
		}
		return model.Task{}, db.MapError("task.scan", err)
	}
	spend, err := decimal.NewFromString(spendStr)
	if err != nil {
		return model.Task{}, fmt.Errorf("task.scan spend: %w", err)
	}
	t.Source = model.TaskSource(source)
	t.Flow = model.ParseTaskKind(flow)
	t.Status = model.TaskStatus(status)
	t.Spend = spend
	t.AgentType = model.AgentType(agentType)
	return t, nil
}

// ==================== 9. TaskPhaseStore [TENANT] ====================

type taskPhaseStore struct {
	baseStore
}

// NewTaskPhaseStore constructs a tenant-scoped PostgreSQL TaskPhaseStore.
func NewTaskPhaseStore(pool *pgxpool.Pool) store.TaskPhaseStore {
	return &taskPhaseStore{baseStore: baseStore{pool: pool}}
}

func (s *taskPhaseStore) FindPhasesJSON(ctx context.Context, taskID string) ([]byte, bool, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, false, err
	}
	var raw []byte
	err = s.q(ctx).QueryRow(ctx, `
		SELECT phases_json
		  FROM task_phase
		 WHERE company_id = $1 AND task_id = $2`,
		cid, taskID,
	).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, db.MapError("task_phase.find", err)
	}
	return raw, true, nil
}

func (s *taskPhaseStore) Save(ctx context.Context, taskID string, phasesJSON []byte) error {
	cid, err := s.company(ctx)
	if err != nil {
		return err
	}
	payload := bytes.TrimSpace(phasesJSON)
	if len(payload) == 0 {
		payload = []byte("[]")
	}
	_, err = s.q(ctx).Exec(ctx, `
		INSERT INTO task_phase (company_id, task_id, phases_json, updated_at)
		VALUES ($1, $2, $3::jsonb, $4)
		ON CONFLICT (company_id, task_id) DO UPDATE SET
			phases_json = EXCLUDED.phases_json,
			updated_at  = EXCLUDED.updated_at`,
		cid, taskID, string(payload), utc(time.Now()),
	)
	return db.MapError("task_phase.save", err)
}

func (s *taskPhaseStore) Delete(ctx context.Context, taskID string) error {
	cid, err := s.company(ctx)
	if err != nil {
		return err
	}
	_, err = s.q(ctx).Exec(ctx, `
		DELETE FROM task_phase
		 WHERE company_id = $1 AND task_id = $2`,
		cid, taskID,
	)
	return db.MapError("task_phase.delete", err)
}

// ==================== 10. TaskRunStateStore [TENANT] ====================

type taskRunStateStore struct {
	baseStore
}

// NewTaskRunStateStore constructs a tenant-scoped PostgreSQL TaskRunStateStore.
func NewTaskRunStateStore(pool *pgxpool.Pool) store.TaskRunStateStore {
	return &taskRunStateStore{baseStore: baseStore{pool: pool}}
}

func (s *taskRunStateStore) Find(ctx context.Context, taskID string) (*model.TaskRunState, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	var st model.TaskRunState
	err = s.q(ctx).QueryRow(ctx, `
		SELECT task_id, agent_session_id, failure_count, attempt_count, updated_at
		  FROM task_run_state
		 WHERE company_id = $1 AND task_id = $2`,
		cid, taskID,
	).Scan(&st.TaskID, &st.AgentSessionID, &st.FailureCount, &st.AttemptCount, &st.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, db.MapError("task_run_state.find", err)
	}
	return &st, nil
}

func (s *taskRunStateStore) Save(ctx context.Context, st model.TaskRunState) (*model.TaskRunState, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	st.UpdatedAt = utc(st.UpdatedAt)
	_, err = s.q(ctx).Exec(ctx, `
		INSERT INTO task_run_state (
			company_id, task_id, agent_session_id, failure_count, attempt_count, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (company_id, task_id) DO UPDATE SET
			agent_session_id = EXCLUDED.agent_session_id,
			failure_count    = EXCLUDED.failure_count,
			attempt_count    = EXCLUDED.attempt_count,
			updated_at       = EXCLUDED.updated_at`,
		cid, st.TaskID, st.AgentSessionID, st.FailureCount, st.AttemptCount, st.UpdatedAt,
	)
	if err != nil {
		return nil, db.MapError("task_run_state.save", err)
	}
	return &st, nil
}

func (s *taskRunStateStore) Delete(ctx context.Context, taskID string) error {
	cid, err := s.company(ctx)
	if err != nil {
		return err
	}
	_, err = s.q(ctx).Exec(ctx, `
		DELETE FROM task_run_state
		 WHERE company_id = $1 AND task_id = $2`,
		cid, taskID,
	)
	return db.MapError("task_run_state.delete", err)
}

// ==================== 11. TaskAgentStore [TENANT] ====================

type taskAgentStore struct {
	baseStore
}

// NewTaskAgentStore constructs a tenant-scoped PostgreSQL TaskAgentStore.
func NewTaskAgentStore(pool *pgxpool.Pool) store.TaskAgentStore {
	return &taskAgentStore{baseStore: baseStore{pool: pool}}
}

// Link upserts task-to-agent provenance. Blank taskID or agentID is a no-op after
// fail-closed tenant validation; re-linking refreshes created_at (Java parity Option 1A).
func (s *taskAgentStore) Link(ctx context.Context, taskID, agentID, sessionID, messageID string) error {
	cid, err := s.company(ctx)
	if err != nil {
		return err
	}
	if taskID == "" || agentID == "" {
		return nil
	}
	_, err = s.q(ctx).Exec(ctx, `
		INSERT INTO task_agent (company_id, task_id, agent_id, session_id, message_id, created_at)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (company_id, task_id) DO UPDATE SET
			agent_id   = EXCLUDED.agent_id,
			session_id = EXCLUDED.session_id,
			message_id = EXCLUDED.message_id,
			created_at = EXCLUDED.created_at`,
		cid, taskID, agentID, sessionID, messageID, utc(time.Now()),
	)
	return db.MapError("task_agent.link", err)
}

func (s *taskAgentStore) TasksForAgent(ctx context.Context, agentID string) ([]string, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	if agentID == "" {
		return []string{}, nil
	}
	rows, err := s.q(ctx).Query(ctx, `
		SELECT task_id
		  FROM task_agent
		 WHERE company_id = $1 AND agent_id = $2
		 ORDER BY created_at DESC`,
		cid, agentID,
	)
	if err != nil {
		return nil, db.MapError("task_agent.tasks_for_agent", err)
	}
	defer rows.Close()

	out := make([]string, 0)
	for rows.Next() {
		var tid string
		if err := rows.Scan(&tid); err != nil {
			return nil, db.MapError("task_agent.tasks_for_agent.scan", err)
		}
		out = append(out, tid)
	}
	if err := rows.Err(); err != nil {
		return nil, db.MapError("task_agent.tasks_for_agent.rows", err)
	}
	return out, nil
}

func (s *taskAgentStore) AgentOf(ctx context.Context, taskID string) (string, bool, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return "", false, err
	}
	if taskID == "" {
		return "", false, nil
	}
	var aid string
	err = s.q(ctx).QueryRow(ctx, `
		SELECT agent_id
		  FROM task_agent
		 WHERE company_id = $1 AND task_id = $2`,
		cid, taskID,
	).Scan(&aid)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, db.MapError("task_agent.agent_of", err)
	}
	return aid, true, nil
}

func (s *taskAgentStore) Origin(ctx context.Context, taskID string) (*model.TaskOrigin, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	if taskID == "" {
		return nil, nil
	}
	var o model.TaskOrigin
	err = s.q(ctx).QueryRow(ctx, `
		SELECT task_id, agent_id, session_id, message_id
		  FROM task_agent
		 WHERE company_id = $1 AND task_id = $2`,
		cid, taskID,
	).Scan(&o.TaskID, &o.AgentID, &o.SessionID, &o.MessageID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, db.MapError("task_agent.origin", err)
	}
	return &o, nil
}

func (s *taskAgentStore) OriginsForAgent(ctx context.Context, agentID string) ([]model.TaskOrigin, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	if agentID == "" {
		return []model.TaskOrigin{}, nil
	}
	rows, err := s.q(ctx).Query(ctx, `
		SELECT task_id, agent_id, session_id, message_id
		  FROM task_agent
		 WHERE company_id = $1 AND agent_id = $2
		 ORDER BY created_at DESC`,
		cid, agentID,
	)
	if err != nil {
		return nil, db.MapError("task_agent.origins_for_agent", err)
	}
	defer rows.Close()

	out := make([]model.TaskOrigin, 0)
	for rows.Next() {
		var o model.TaskOrigin
		if err := rows.Scan(&o.TaskID, &o.AgentID, &o.SessionID, &o.MessageID); err != nil {
			return nil, db.MapError("task_agent.origins_for_agent.scan", err)
		}
		out = append(out, o)
	}
	if err := rows.Err(); err != nil {
		return nil, db.MapError("task_agent.origins_for_agent.rows", err)
	}
	return out, nil
}

// ==================== 12. TaskLinkStore [TENANT] ====================

type taskLinkStore struct {
	baseStore
}

// NewTaskLinkStore constructs a tenant-scoped PostgreSQL TaskLinkStore.
func NewTaskLinkStore(pool *pgxpool.Pool) store.TaskLinkStore {
	return &taskLinkStore{baseStore: baseStore{pool: pool}}
}

func (s *taskLinkStore) Save(ctx context.Context, l model.TaskLink) error {
	cid, err := s.company(ctx)
	if err != nil {
		return err
	}
	_, err = s.q(ctx).Exec(ctx, `
		INSERT INTO task_link (company_id, task_id, parent_id, continues_from, created_at)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (company_id, task_id) DO NOTHING`,
		cid, l.TaskID, l.ParentID, l.ContinuesFrom, utc(l.CreatedAt),
	)
	return db.MapError("task_link.save", err)
}

func (s *taskLinkStore) Find(ctx context.Context, taskID string) (*model.TaskLink, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	var l model.TaskLink
	err = s.q(ctx).QueryRow(ctx, `
		SELECT task_id, parent_id, continues_from, created_at
		  FROM task_link
		 WHERE company_id = $1 AND task_id = $2`,
		cid, taskID,
	).Scan(&l.TaskID, &l.ParentID, &l.ContinuesFrom, &l.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, db.MapError("task_link.find", err)
	}
	return &l, nil
}

func (s *taskLinkStore) All(ctx context.Context) ([]model.TaskLink, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.q(ctx).Query(ctx, `
		SELECT task_id, parent_id, continues_from, created_at
		  FROM task_link
		 WHERE company_id = $1`,
		cid,
	)
	if err != nil {
		return nil, db.MapError("task_link.all", err)
	}
	defer rows.Close()

	out := make([]model.TaskLink, 0)
	for rows.Next() {
		var l model.TaskLink
		if err := rows.Scan(&l.TaskID, &l.ParentID, &l.ContinuesFrom, &l.CreatedAt); err != nil {
			return nil, db.MapError("task_link.all.scan", err)
		}
		out = append(out, l)
	}
	if err := rows.Err(); err != nil {
		return nil, db.MapError("task_link.all.rows", err)
	}
	return out, nil
}

func (s *taskLinkStore) Children(ctx context.Context, parentID string) ([]string, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	if parentID == "" {
		return []string{}, nil
	}
	rows, err := s.q(ctx).Query(ctx, `
		SELECT task_id
		  FROM task_link
		 WHERE company_id = $1 AND parent_id <> '' AND parent_id = $2
		 ORDER BY created_at ASC`,
		cid, parentID,
	)
	if err != nil {
		return nil, db.MapError("task_link.children", err)
	}
	defer rows.Close()

	out := make([]string, 0)
	for rows.Next() {
		var tid string
		if err := rows.Scan(&tid); err != nil {
			return nil, db.MapError("task_link.children.scan", err)
		}
		out = append(out, tid)
	}
	if err := rows.Err(); err != nil {
		return nil, db.MapError("task_link.children.rows", err)
	}
	return out, nil
}

func (s *taskLinkStore) FollowUps(ctx context.Context, taskID string) ([]string, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	if taskID == "" {
		return []string{}, nil
	}
	rows, err := s.q(ctx).Query(ctx, `
		SELECT task_id
		  FROM task_link
		 WHERE company_id = $1 AND continues_from <> '' AND continues_from = $2
		 ORDER BY created_at ASC`,
		cid, taskID,
	)
	if err != nil {
		return nil, db.MapError("task_link.follow_ups", err)
	}
	defer rows.Close()

	out := make([]string, 0)
	for rows.Next() {
		var tid string
		if err := rows.Scan(&tid); err != nil {
			return nil, db.MapError("task_link.follow_ups.scan", err)
		}
		out = append(out, tid)
	}
	if err := rows.Err(); err != nil {
		return nil, db.MapError("task_link.follow_ups.rows", err)
	}
	return out, nil
}

// ==================== 13. TaskTagStore [TENANT] ====================

type taskTagStore struct {
	baseStore
}

// NewTaskTagStore constructs a tenant-scoped PostgreSQL TaskTagStore.
func NewTaskTagStore(pool *pgxpool.Pool) store.TaskTagStore {
	return &taskTagStore{baseStore: baseStore{pool: pool}}
}

func (s *taskTagStore) Set(ctx context.Context, taskID string, tags []string) error {
	cid, err := s.company(ctx)
	if err != nil {
		return err
	}
	_, err = s.q(ctx).Exec(ctx, `
		INSERT INTO task_tag (company_id, task_id, tags, updated_at)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (company_id, task_id) DO UPDATE SET
			tags       = EXCLUDED.tags,
			updated_at = EXCLUDED.updated_at`,
		cid, taskID, joinLines(tags), utc(time.Now()),
	)
	return db.MapError("task_tag.set", err)
}

func (s *taskTagStore) Tags(ctx context.Context, taskID string) ([]string, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	var raw string
	err = s.q(ctx).QueryRow(ctx, `
		SELECT tags
		  FROM task_tag
		 WHERE company_id = $1 AND task_id = $2`,
		cid, taskID,
	).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return []string{}, nil
	}
	if err != nil {
		return nil, db.MapError("task_tag.tags", err)
	}
	return splitTrimmedLines(raw), nil
}

func (s *taskTagStore) All(ctx context.Context) (map[string][]string, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.q(ctx).Query(ctx, `
		SELECT task_id, tags
		  FROM task_tag
		 WHERE company_id = $1 AND tags <> ''`,
		cid,
	)
	if err != nil {
		return nil, db.MapError("task_tag.all", err)
	}
	defer rows.Close()

	out := make(map[string][]string)
	for rows.Next() {
		var tid, raw string
		if err := rows.Scan(&tid, &raw); err != nil {
			return nil, db.MapError("task_tag.all.scan", err)
		}
		if tags := splitTrimmedLines(raw); len(tags) > 0 {
			out[tid] = tags
		}
	}
	if err := rows.Err(); err != nil {
		return nil, db.MapError("task_tag.all.rows", err)
	}
	return out, nil
}

func splitTrimmedLines(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return []string{}
	}
	parts := strings.Split(raw, "\n")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// ==================== 14. AutomationStore [TENANT] ====================

type automationStore struct {
	baseStore
}

// NewAutomationStore constructs a tenant-scoped PostgreSQL AutomationStore.
func NewAutomationStore(pool *pgxpool.Pool) store.AutomationStore {
	return &automationStore{baseStore: baseStore{pool: pool}}
}

func (s *automationStore) List(ctx context.Context) ([]model.Automation, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.q(ctx).Query(ctx, `
		SELECT id, name, prompt, type, cron, run_at, timezone, model, overlap_policy,
		       enabled, source, owner, api_token_hash, next_run_at, last_run_at,
		       last_task_id, created_at, updated_at
		  FROM automation
		 WHERE company_id = $1
		 ORDER BY created_at DESC`,
		cid,
	)
	if err != nil {
		return nil, db.MapError("automation.list", err)
	}
	defer rows.Close()

	out := make([]model.Automation, 0)
	for rows.Next() {
		a, err := scanAutomation(rows)
		if err != nil {
			return nil, db.MapError("automation.list.scan", err)
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, db.MapError("automation.list.rows", err)
	}
	return out, nil
}

func (s *automationStore) Find(ctx context.Context, id string) (*model.Automation, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	row := s.q(ctx).QueryRow(ctx, `
		SELECT id, name, prompt, type, cron, run_at, timezone, model, overlap_policy,
		       enabled, source, owner, api_token_hash, next_run_at, last_run_at,
		       last_task_id, created_at, updated_at
		  FROM automation
		 WHERE company_id = $1 AND id = $2`,
		cid, id,
	)
	a, err := scanAutomation(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, db.MapError("automation.find", err)
	}
	return &a, nil
}

func (s *automationStore) Save(ctx context.Context, a model.Automation) (*model.Automation, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	if a.Timezone == "" {
		a.Timezone = "Asia/Shanghai"
	}
	if a.Overlap == "" {
		a.Overlap = model.OverlapSkip
	}
	if a.Source == "" {
		a.Source = "manual"
	}
	a.RunAt = utcPtr(a.RunAt)
	a.NextRunAt = utcPtr(a.NextRunAt)
	a.LastRunAt = utcPtr(a.LastRunAt)
	a.CreatedAt = utc(a.CreatedAt)
	a.UpdatedAt = utc(a.UpdatedAt)

	_, err = s.q(ctx).Exec(ctx, `
		INSERT INTO automation (
			company_id, id, name, prompt, type, cron, run_at, timezone, model, overlap_policy,
			enabled, source, owner, api_token_hash, next_run_at, last_run_at,
			last_task_id, created_at, updated_at
		) VALUES (
			$1, $2, $3, $4, $5, $6, $7, $8, $9, $10,
			$11, $12, $13, $14, $15, $16,
			$17, $18, $19
		)
		ON CONFLICT (company_id, id) DO UPDATE SET
			name           = EXCLUDED.name,
			prompt         = EXCLUDED.prompt,
			type           = EXCLUDED.type,
			cron           = EXCLUDED.cron,
			run_at         = EXCLUDED.run_at,
			timezone       = EXCLUDED.timezone,
			model          = EXCLUDED.model,
			overlap_policy = EXCLUDED.overlap_policy,
			enabled        = EXCLUDED.enabled,
			source         = EXCLUDED.source,
			owner          = EXCLUDED.owner,
			api_token_hash = EXCLUDED.api_token_hash,
			next_run_at    = EXCLUDED.next_run_at,
			last_run_at    = EXCLUDED.last_run_at,
			last_task_id   = EXCLUDED.last_task_id,
			updated_at     = EXCLUDED.updated_at`,
		cid, a.ID, a.Name, a.Prompt, string(a.Type), a.Cron, a.RunAt, a.Timezone, a.Model, string(a.Overlap),
		a.Enabled, a.Source, a.Owner, a.APITokenHash, a.NextRunAt, a.LastRunAt,
		a.LastTaskID, a.CreatedAt, a.UpdatedAt,
	)
	if err != nil {
		return nil, db.MapError("automation.save", err)
	}
	return &a, nil
}

// Delete removes only the automation definition row, preserving automation_run history for auditability.
func (s *automationStore) Delete(ctx context.Context, id string) error {
	cid, err := s.company(ctx)
	if err != nil {
		return err
	}
	_, err = s.q(ctx).Exec(ctx, `
		DELETE FROM automation
		 WHERE company_id = $1 AND id = $2`,
		cid, id,
	)
	return db.MapError("automation.delete", err)
}

func (s *automationStore) AppendRun(ctx context.Context, r model.AutomationRun) error {
	cid, err := s.company(ctx)
	if err != nil {
		return err
	}
	_, err = s.q(ctx).Exec(ctx, `
		INSERT INTO automation_run (
			company_id, id, automation_id, trigger_kind, task_id, skipped_reason, fired_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7)`,
		cid, r.ID, r.AutomationID, r.Trigger, r.TaskID, r.SkippedReason, utc(r.FiredAt),
	)
	return db.MapError("automation_run.append", err)
}

func (s *automationStore) ListRuns(ctx context.Context, automationID string, limit int) ([]model.AutomationRun, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	limit = clampLimit(limit, 50, 1000)
	rows, err := s.q(ctx).Query(ctx, `
		SELECT id, automation_id, trigger_kind, task_id, skipped_reason, fired_at
		  FROM automation_run
		 WHERE company_id = $1 AND automation_id = $2
		 ORDER BY fired_at DESC
		 LIMIT $3`,
		cid, automationID, limit,
	)
	if err != nil {
		return nil, db.MapError("automation_run.list", err)
	}
	defer rows.Close()

	out := make([]model.AutomationRun, 0)
	for rows.Next() {
		var r model.AutomationRun
		if err := rows.Scan(&r.ID, &r.AutomationID, &r.Trigger, &r.TaskID, &r.SkippedReason, &r.FiredAt); err != nil {
			return nil, db.MapError("automation_run.list.scan", err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, db.MapError("automation_run.list.rows", err)
	}
	return out, nil
}

func (s *automationStore) FindRunByTask(ctx context.Context, taskID string) (*model.AutomationRun, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	if taskID == "" {
		return nil, nil
	}
	var r model.AutomationRun
	err = s.q(ctx).QueryRow(ctx, `
		SELECT id, automation_id, trigger_kind, task_id, skipped_reason, fired_at
		  FROM automation_run
		 WHERE company_id = $1 AND task_id <> '' AND task_id = $2
		 ORDER BY fired_at DESC
		 LIMIT 1`,
		cid, taskID,
	).Scan(&r.ID, &r.AutomationID, &r.Trigger, &r.TaskID, &r.SkippedReason, &r.FiredAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, db.MapError("automation_run.find_by_task", err)
	}
	return &r, nil
}

func scanAutomation(row pgx.Row) (model.Automation, error) {
	var (
		a       model.Automation
		typ     string
		overlap string
	)
	if err := row.Scan(
		&a.ID, &a.Name, &a.Prompt, &typ, &a.Cron, &a.RunAt, &a.Timezone, &a.Model, &overlap,
		&a.Enabled, &a.Source, &a.Owner, &a.APITokenHash, &a.NextRunAt, &a.LastRunAt,
		&a.LastTaskID, &a.CreatedAt, &a.UpdatedAt,
	); err != nil {
		return model.Automation{}, err
	}
	a.Type = model.AutomationType(typ)
	a.Overlap = model.OverlapPolicy(overlap)
	return a, nil
}
