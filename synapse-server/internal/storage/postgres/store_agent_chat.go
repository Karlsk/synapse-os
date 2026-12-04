package postgres

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/Karlsk/synapse-os/internal/core/model"
	"github.com/Karlsk/synapse-os/internal/core/store"
	"github.com/Karlsk/synapse-os/internal/infra/db"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	_ store.AgentStore            = (*agentStore)(nil)
	_ store.AgentMemberStore      = (*agentMemberStore)(nil)
	_ store.AgentInviteStore      = (*agentInviteStore)(nil)
	_ store.AgentParentStore      = (*agentParentStore)(nil)
	_ store.AgentMemoryStateStore = (*agentMemoryStateStore)(nil)
	_ store.AgentLogStore         = (*agentLogStore)(nil)
	_ store.ChatStore             = (*chatStore)(nil)
)

// ==================== 1. AgentStore [TENANT] ====================

type agentStore struct {
	baseStore
}

// NewAgentStore constructs a tenant-scoped PostgreSQL AgentStore.
func NewAgentStore(pool *pgxpool.Pool) store.AgentStore {
	return &agentStore{baseStore: baseStore{pool: pool}}
}

func (s *agentStore) Create(ctx context.Context, a model.Agent) (*model.Agent, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	if a.Status == "" {
		a.Status = model.AgentStatusActive
	}
	if a.Kind == "" {
		a.Kind = model.AgentKindStandard
	}
	a.CreatedAt = utc(a.CreatedAt)
	a.UpdatedAt = utc(a.UpdatedAt)
	_, err = s.q(ctx).Exec(ctx, `
		INSERT INTO agent (
			company_id, id, name, avatar, persona, model, status,
			owner, kind, managed_by, created_at, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)`,
		cid, a.ID, a.Name, a.Avatar, a.Persona, a.Model, string(a.Status),
		a.Owner, string(a.Kind), a.ManagedBy, a.CreatedAt, a.UpdatedAt,
	)
	if err != nil {
		return nil, db.MapError("agent.create", err)
	}
	return &a, nil
}

func (s *agentStore) Find(ctx context.Context, id string) (*model.Agent, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	row := s.q(ctx).QueryRow(ctx, `
		SELECT id, name, avatar, persona, model, status,
		       owner, kind, managed_by, created_at, updated_at
		  FROM agent
		 WHERE company_id = $1 AND id = $2`,
		cid, id,
	)
	a, err := scanAgent(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, db.MapError("agent.find", err)
	}
	return &a, nil
}

func (s *agentStore) List(ctx context.Context) ([]model.Agent, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.q(ctx).Query(ctx, `
		SELECT id, name, avatar, persona, model, status,
		       owner, kind, managed_by, created_at, updated_at
		  FROM agent
		 WHERE company_id = $1
		 ORDER BY updated_at DESC`,
		cid,
	)
	if err != nil {
		return nil, db.MapError("agent.list", err)
	}
	defer rows.Close()

	out := make([]model.Agent, 0)
	for rows.Next() {
		a, err := scanAgent(rows)
		if err != nil {
			return nil, db.MapError("agent.list.scan", err)
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, db.MapError("agent.list.rows", err)
	}
	return out, nil
}

func (s *agentStore) Update(ctx context.Context, a model.Agent) error {
	cid, err := s.company(ctx)
	if err != nil {
		return err
	}
	if a.Status == "" {
		a.Status = model.AgentStatusActive
	}
	if a.Kind == "" {
		a.Kind = model.AgentKindStandard
	}
	_, err = s.q(ctx).Exec(ctx, `
		INSERT INTO agent (
			company_id, id, name, avatar, persona, model, status,
			owner, kind, managed_by, created_at, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
		ON CONFLICT (company_id, id) DO UPDATE SET
			name       = EXCLUDED.name,
			avatar     = EXCLUDED.avatar,
			persona    = EXCLUDED.persona,
			model      = EXCLUDED.model,
			status     = EXCLUDED.status,
			owner      = EXCLUDED.owner,
			kind       = EXCLUDED.kind,
			managed_by = EXCLUDED.managed_by,
			updated_at = EXCLUDED.updated_at`,
		cid, a.ID, a.Name, a.Avatar, a.Persona, a.Model, string(a.Status),
		a.Owner, string(a.Kind), a.ManagedBy, utc(a.CreatedAt), utc(a.UpdatedAt),
	)
	return db.MapError("agent.update", err)
}

func scanAgent(row pgx.Row) (model.Agent, error) {
	var (
		a      model.Agent
		status string
		kind   string
	)
	if err := row.Scan(
		&a.ID, &a.Name, &a.Avatar, &a.Persona, &a.Model, &status,
		&a.Owner, &kind, &a.ManagedBy, &a.CreatedAt, &a.UpdatedAt,
	); err != nil {
		return model.Agent{}, err
	}
	a.Status = model.AgentStatus(status)
	if kind == "" {
		a.Kind = model.AgentKindStandard
	} else {
		a.Kind = model.AgentKind(kind)
	}
	return a, nil
}

// ==================== 2. AgentMemberStore [TENANT] ====================

type agentMemberStore struct {
	baseStore
}

// NewAgentMemberStore constructs a tenant-scoped PostgreSQL AgentMemberStore.
func NewAgentMemberStore(pool *pgxpool.Pool) store.AgentMemberStore {
	return &agentMemberStore{baseStore: baseStore{pool: pool}}
}

func (s *agentMemberStore) Save(ctx context.Context, m model.AgentMember) error {
	cid, err := s.company(ctx)
	if err != nil {
		return err
	}
	_, err = s.q(ctx).Exec(ctx, `
		INSERT INTO agent_member (
			company_id, agent_id, username, added_by, active, created_at, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (company_id, agent_id, username) DO UPDATE SET
			added_by   = EXCLUDED.added_by,
			active     = EXCLUDED.active,
			updated_at = EXCLUDED.updated_at`,
		cid, m.AgentID, m.Username, m.AddedBy, m.Active, utc(m.CreatedAt), utc(m.UpdatedAt),
	)
	return db.MapError("agent_member.save", err)
}

func (s *agentMemberStore) Members(ctx context.Context, agentID string) ([]model.AgentMember, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.q(ctx).Query(ctx, `
		SELECT agent_id, username, added_by, active, created_at, updated_at
		  FROM agent_member
		 WHERE company_id = $1 AND agent_id = $2 AND active = TRUE
		 ORDER BY created_at ASC`,
		cid, agentID,
	)
	if err != nil {
		return nil, db.MapError("agent_member.list", err)
	}
	defer rows.Close()

	out := make([]model.AgentMember, 0)
	for rows.Next() {
		var m model.AgentMember
		if err := rows.Scan(&m.AgentID, &m.Username, &m.AddedBy, &m.Active, &m.CreatedAt, &m.UpdatedAt); err != nil {
			return nil, db.MapError("agent_member.list.scan", err)
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, db.MapError("agent_member.list.rows", err)
	}
	return out, nil
}

func (s *agentMemberStore) AgentsOf(ctx context.Context, userID string) ([]string, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.q(ctx).Query(ctx, `
		SELECT agent_id
		  FROM agent_member
		 WHERE company_id = $1 AND username = $2 AND active = TRUE`,
		cid, userID,
	)
	if err != nil {
		return nil, db.MapError("agent_member.agents_of", err)
	}
	defer rows.Close()

	out := make([]string, 0)
	for rows.Next() {
		var aid string
		if err := rows.Scan(&aid); err != nil {
			return nil, db.MapError("agent_member.agents_of.scan", err)
		}
		out = append(out, aid)
	}
	if err := rows.Err(); err != nil {
		return nil, db.MapError("agent_member.agents_of.rows", err)
	}
	return out, nil
}

// ==================== 3. AgentInviteStore [TENANT] ====================

type agentInviteStore struct {
	baseStore
}

// NewAgentInviteStore constructs a tenant-scoped PostgreSQL AgentInviteStore.
func NewAgentInviteStore(pool *pgxpool.Pool) store.AgentInviteStore {
	return &agentInviteStore{baseStore: baseStore{pool: pool}}
}

func (s *agentInviteStore) Save(ctx context.Context, inv model.AgentInvite) error {
	cid, err := s.company(ctx)
	if err != nil {
		return err
	}
	status := inv.Status
	if status == "" {
		status = model.AgentInvitePending
	}
	_, err = s.q(ctx).Exec(ctx, `
		INSERT INTO agent_invite (
			company_id, id, agent_id, owner, usernames, session_id, message_id,
			status, created_at, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		ON CONFLICT (company_id, id) DO UPDATE SET
			usernames  = EXCLUDED.usernames,
			session_id = EXCLUDED.session_id,
			message_id = EXCLUDED.message_id,
			status     = EXCLUDED.status,
			updated_at = EXCLUDED.updated_at`,
		cid, inv.ID, inv.AgentID, inv.Owner, joinCSV(inv.Usernames),
		inv.SessionID, inv.MessageID, string(status), utc(inv.CreatedAt), utc(inv.UpdatedAt),
	)
	return db.MapError("agent_invite.save", err)
}

func (s *agentInviteStore) Find(ctx context.Context, id string) (*model.AgentInvite, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	row := s.q(ctx).QueryRow(ctx, `
		SELECT id, agent_id, owner, usernames, session_id, message_id,
		       status, created_at, updated_at
		  FROM agent_invite
		 WHERE company_id = $1 AND id = $2`,
		cid, id,
	)
	inv, err := scanAgentInvite(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, db.MapError("agent_invite.find", err)
	}
	return &inv, nil
}

func (s *agentInviteStore) ForAgent(ctx context.Context, agentID string) ([]model.AgentInvite, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.q(ctx).Query(ctx, `
		SELECT id, agent_id, owner, usernames, session_id, message_id,
		       status, created_at, updated_at
		  FROM agent_invite
		 WHERE company_id = $1 AND agent_id = $2
		 ORDER BY created_at DESC`,
		cid, agentID,
	)
	if err != nil {
		return nil, db.MapError("agent_invite.for_agent", err)
	}
	defer rows.Close()

	out := make([]model.AgentInvite, 0)
	for rows.Next() {
		inv, err := scanAgentInvite(rows)
		if err != nil {
			return nil, db.MapError("agent_invite.for_agent.scan", err)
		}
		out = append(out, inv)
	}
	if err := rows.Err(); err != nil {
		return nil, db.MapError("agent_invite.for_agent.rows", err)
	}
	return out, nil
}

func scanAgentInvite(row pgx.Row) (model.AgentInvite, error) {
	var (
		inv    model.AgentInvite
		names  string
		status string
	)
	if err := row.Scan(
		&inv.ID, &inv.AgentID, &inv.Owner, &names, &inv.SessionID, &inv.MessageID,
		&status, &inv.CreatedAt, &inv.UpdatedAt,
	); err != nil {
		return model.AgentInvite{}, err
	}
	inv.Usernames = splitCSV(names)
	inv.Status = model.AgentInviteStatus(status)
	return inv, nil
}

// ==================== 4. AgentParentStore [TENANT] ====================

type agentParentStore struct {
	baseStore
}

// NewAgentParentStore constructs a tenant-scoped PostgreSQL AgentParentStore.
func NewAgentParentStore(pool *pgxpool.Pool) store.AgentParentStore {
	return &agentParentStore{baseStore: baseStore{pool: pool}}
}

func (s *agentParentStore) Set(ctx context.Context, agentID, parentID string) error {
	cid, err := s.company(ctx)
	if err != nil {
		return err
	}
	if strings.TrimSpace(parentID) == "" {
		_, err = s.q(ctx).Exec(ctx, `
			DELETE FROM agent_parent
			 WHERE company_id = $1 AND agent_id = $2`,
			cid, agentID,
		)
		return db.MapError("agent_parent.delete", err)
	}
	_, err = s.q(ctx).Exec(ctx, `
		INSERT INTO agent_parent (company_id, agent_id, parent_id, updated_at)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (company_id, agent_id) DO UPDATE SET
			parent_id  = EXCLUDED.parent_id,
			updated_at = EXCLUDED.updated_at`,
		cid, agentID, parentID, utc(time.Now()),
	)
	return db.MapError("agent_parent.set", err)
}

func (s *agentParentStore) ParentOf(ctx context.Context, agentID string) (string, bool, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return "", false, err
	}
	var pid string
	err = s.q(ctx).QueryRow(ctx, `
		SELECT parent_id
		  FROM agent_parent
		 WHERE company_id = $1 AND agent_id = $2`,
		cid, agentID,
	).Scan(&pid)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, db.MapError("agent_parent.parent_of", err)
	}
	if strings.TrimSpace(pid) == "" {
		return "", false, nil
	}
	return pid, true, nil
}

func (s *agentParentStore) All(ctx context.Context) (map[string]string, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.q(ctx).Query(ctx, `
		SELECT agent_id, parent_id
		  FROM agent_parent
		 WHERE company_id = $1`,
		cid,
	)
	if err != nil {
		return nil, db.MapError("agent_parent.all", err)
	}
	defer rows.Close()

	out := make(map[string]string)
	for rows.Next() {
		var aid, pid string
		if err := rows.Scan(&aid, &pid); err != nil {
			return nil, db.MapError("agent_parent.all.scan", err)
		}
		if strings.TrimSpace(pid) != "" {
			out[aid] = pid
		}
	}
	if err := rows.Err(); err != nil {
		return nil, db.MapError("agent_parent.all.rows", err)
	}
	return out, nil
}

// ==================== 5. AgentMemoryStateStore [TENANT] ====================

type agentMemoryStateStore struct {
	baseStore
}

// NewAgentMemoryStateStore constructs a tenant-scoped PostgreSQL AgentMemoryStateStore.
func NewAgentMemoryStateStore(pool *pgxpool.Pool) store.AgentMemoryStateStore {
	return &agentMemoryStateStore{baseStore: baseStore{pool: pool}}
}

func (s *agentMemoryStateStore) Find(ctx context.Context, agentID string) (*model.AgentMemoryState, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	var st model.AgentMemoryState
	err = s.q(ctx).QueryRow(ctx, `
		SELECT agent_id, owner, summarized_until, last_model,
		       session_failures, memory, updated_at
		  FROM agent_memory
		 WHERE company_id = $1 AND agent_id = $2`,
		cid, agentID,
	).Scan(
		&st.AgentID, &st.Owner, &st.SummarizedUntil, &st.LastModel,
		&st.SessionFailures, &st.Memory, &st.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, db.MapError("agent_memory.find", err)
	}
	return &st, nil
}

func (s *agentMemoryStateStore) Save(ctx context.Context, state model.AgentMemoryState) (*model.AgentMemoryState, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	state.SummarizedUntil = utcPtr(state.SummarizedUntil)
	state.UpdatedAt = utc(state.UpdatedAt)
	_, err = s.q(ctx).Exec(ctx, `
		INSERT INTO agent_memory (
			company_id, agent_id, owner, summarized_until, last_model,
			session_failures, memory, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (company_id, agent_id) DO UPDATE SET
			owner            = EXCLUDED.owner,
			summarized_until = EXCLUDED.summarized_until,
			last_model       = EXCLUDED.last_model,
			session_failures = EXCLUDED.session_failures,
			memory           = EXCLUDED.memory,
			updated_at       = EXCLUDED.updated_at`,
		cid, state.AgentID, state.Owner, state.SummarizedUntil, state.LastModel,
		state.SessionFailures, state.Memory, state.UpdatedAt,
	)
	if err != nil {
		return nil, db.MapError("agent_memory.save", err)
	}
	return &state, nil
}

func (s *agentMemoryStateStore) Delete(ctx context.Context, agentID string) error {
	cid, err := s.company(ctx)
	if err != nil {
		return err
	}
	_, err = s.q(ctx).Exec(ctx, `
		DELETE FROM agent_memory
		 WHERE company_id = $1 AND agent_id = $2`,
		cid, agentID,
	)
	return db.MapError("agent_memory.delete", err)
}

// ==================== 6. AgentLogStore [TENANT] ====================

type agentLogStore struct {
	baseStore
}

// NewAgentLogStore constructs a tenant-scoped PostgreSQL AgentLogStore.
func NewAgentLogStore(pool *pgxpool.Pool) store.AgentLogStore {
	return &agentLogStore{baseStore: baseStore{pool: pool}}
}

func (s *agentLogStore) Append(ctx context.Context, entry model.AgentLogEntry) error {
	cid, err := s.company(ctx)
	if err != nil {
		return err
	}
	_, err = s.q(ctx).Exec(ctx, `
		INSERT INTO agent_log (
			company_id, id, agent_id, owner, at_time, level, category, summary, detail
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
		cid, entry.ID, entry.AgentID, entry.Owner, utc(entry.At),
		entry.Level, entry.Category, entry.Summary, entry.Detail,
	)
	return db.MapError("agent_log.append", err)
}

func (s *agentLogStore) List(ctx context.Context, agentID, category string, limit int) ([]model.AgentLogEntry, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	limit = clampLimit(limit, 100, 1000)
	cat := strings.TrimSpace(category)
	var rows pgx.Rows
	if cat == "" {
		rows, err = s.q(ctx).Query(ctx, `
			SELECT id, agent_id, owner, at_time, level, category, summary, detail
			  FROM agent_log
			 WHERE company_id = $1 AND agent_id = $2
			 ORDER BY at_time DESC
			 LIMIT $3`,
			cid, agentID, limit,
		)
	} else {
		rows, err = s.q(ctx).Query(ctx, `
			SELECT id, agent_id, owner, at_time, level, category, summary, detail
			  FROM agent_log
			 WHERE company_id = $1 AND agent_id = $2 AND category = $3
			 ORDER BY at_time DESC
			 LIMIT $4`,
			cid, agentID, cat, limit,
		)
	}
	if err != nil {
		return nil, db.MapError("agent_log.list", err)
	}
	defer rows.Close()

	out := make([]model.AgentLogEntry, 0)
	for rows.Next() {
		var e model.AgentLogEntry
		if err := rows.Scan(
			&e.ID, &e.AgentID, &e.Owner, &e.At, &e.Level, &e.Category, &e.Summary, &e.Detail,
		); err != nil {
			return nil, db.MapError("agent_log.list.scan", err)
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, db.MapError("agent_log.list.rows", err)
	}
	return out, nil
}

// Prune deletes logs older than before (when before is non-zero) and enforces
// keepPerAgent per agent in a single tenant-scoped PG17 ROW_NUMBER() window
// query (zero N+1 loops).
func (s *agentLogStore) Prune(ctx context.Context, before time.Time, keepPerAgent int) error {
	cid, err := s.company(ctx)
	if err != nil {
		return err
	}
	if !before.IsZero() {
		if _, err := s.q(ctx).Exec(ctx, `
			DELETE FROM agent_log
			 WHERE company_id = $1 AND at_time < $2`,
			cid, utcExact(before),
		); err != nil {
			return db.MapError("agent_log.prune_time", err)
		}
	}
	if keepPerAgent <= 0 {
		return nil
	}
	_, err = s.q(ctx).Exec(ctx, `
		DELETE FROM agent_log a
		 USING (
			SELECT id FROM (
				SELECT id, ROW_NUMBER() OVER (PARTITION BY agent_id ORDER BY at_time DESC, id DESC) AS rn
				  FROM agent_log
				 WHERE company_id = $1
			) ranked
			WHERE rn > $2
		 ) victim
		 WHERE a.company_id = $1 AND a.id = victim.id`,
		cid, keepPerAgent,
	)
	return db.MapError("agent_log.prune_cap", err)
}

func (s *agentLogStore) DeleteAgent(ctx context.Context, agentID string) error {
	cid, err := s.company(ctx)
	if err != nil {
		return err
	}
	_, err = s.q(ctx).Exec(ctx, `
		DELETE FROM agent_log
		 WHERE company_id = $1 AND agent_id = $2`,
		cid, agentID,
	)
	return db.MapError("agent_log.delete_agent", err)
}

// ==================== 7. ChatStore [TENANT] ====================

type chatStore struct {
	baseStore
}

// NewChatStore constructs a tenant-scoped PostgreSQL ChatStore.
func NewChatStore(pool *pgxpool.Pool) store.ChatStore {
	return &chatStore{baseStore: baseStore{pool: pool}}
}

func (s *chatStore) CreateSession(ctx context.Context, cs model.ChatSession) (*model.ChatSession, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	if cs.AgentType == "" {
		cs.AgentType = model.AgentTypeClaude
	}
	if cs.Status == "" {
		cs.Status = model.SessionStatusActive
	}
	cs.CreatedAt = utc(cs.CreatedAt)
	cs.UpdatedAt = utc(cs.UpdatedAt)
	_, err = s.q(ctx).Exec(ctx, `
		INSERT INTO chat_session (
			company_id, id, title, agent_type, agent_session_id, workspace_dir,
			agent_id, status, created_at, updated_at, model, reason, cli_restarts
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)`,
		cid, cs.ID, cs.Title, string(cs.AgentType), cs.AgentSessionID, cs.WorkspaceDir,
		cs.AgentID, string(cs.Status), cs.CreatedAt, cs.UpdatedAt, cs.Model, cs.Reason, cs.CLIRestarts,
	)
	if err != nil {
		return nil, db.MapError("chat.create_session", err)
	}
	return &cs, nil
}

func (s *chatStore) FindSession(ctx context.Context, sessionID string) (*model.ChatSession, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	row := s.q(ctx).QueryRow(ctx, `
		SELECT id, title, agent_type, agent_session_id, workspace_dir, agent_id,
		       status, created_at, updated_at, model, reason, cli_restarts
		  FROM chat_session
		 WHERE company_id = $1 AND id = $2`,
		cid, sessionID,
	)
	cs, err := scanChatSession(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, db.MapError("chat.find_session", err)
	}
	return &cs, nil
}

func (s *chatStore) ListSessions(ctx context.Context) ([]model.ChatSession, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.q(ctx).Query(ctx, `
		SELECT id, title, agent_type, agent_session_id, workspace_dir, agent_id,
		       status, created_at, updated_at, model, reason, cli_restarts
		  FROM chat_session
		 WHERE company_id = $1
		 ORDER BY updated_at DESC`,
		cid,
	)
	if err != nil {
		return nil, db.MapError("chat.list_sessions", err)
	}
	defer rows.Close()
	return scanChatSessions(rows)
}

func (s *chatStore) ListSessionsByAgent(ctx context.Context, agentID string) ([]model.ChatSession, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	var rows pgx.Rows
	if agentID != "" {
		rows, err = s.q(ctx).Query(ctx, `
			SELECT id, title, agent_type, agent_session_id, workspace_dir, agent_id,
			       status, created_at, updated_at, model, reason, cli_restarts
			  FROM chat_session
			 WHERE company_id = $1 AND agent_id <> '' AND agent_id = $2
			 ORDER BY updated_at DESC`,
			cid, agentID,
		)
	} else {
		rows, err = s.q(ctx).Query(ctx, `
			SELECT id, title, agent_type, agent_session_id, workspace_dir, agent_id,
			       status, created_at, updated_at, model, reason, cli_restarts
			  FROM chat_session
			 WHERE company_id = $1 AND agent_id = $2
			 ORDER BY updated_at DESC`,
			cid, agentID,
		)
	}
	if err != nil {
		return nil, db.MapError("chat.list_sessions_by_agent", err)
	}
	defer rows.Close()
	return scanChatSessions(rows)
}

// UpdateSession updates only the 6 mutable session columns matching Java MysqlChatStore.java:L89-L99,
// preserving agent_id, workspace_dir, model, and reason across SuperAgent/Chat updates.
func (s *chatStore) UpdateSession(ctx context.Context, cs model.ChatSession) error {
	cid, err := s.company(ctx)
	if err != nil {
		return err
	}
	if cs.AgentType == "" {
		cs.AgentType = model.AgentTypeClaude
	}
	if cs.Status == "" {
		cs.Status = model.SessionStatusActive
	}
	_, err = s.q(ctx).Exec(ctx, `
		UPDATE chat_session
		   SET title            = $3,
		       agent_type       = $4,
		       agent_session_id = $5,
		       status           = $6,
		       updated_at       = $7,
		       cli_restarts     = $8
		 WHERE company_id = $1 AND id = $2`,
		cid, cs.ID, cs.Title, string(cs.AgentType), cs.AgentSessionID,
		string(cs.Status), utc(cs.UpdatedAt), cs.CLIRestarts,
	)
	return db.MapError("chat.update_session", err)
}

func (s *chatStore) AppendMessage(ctx context.Context, m model.ChatMessage) (*model.ChatMessage, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	m.CreatedAt = utc(m.CreatedAt)
	_, err = s.q(ctx).Exec(ctx, `
		INSERT INTO chat_message (company_id, id, session_id, role, content, created_at, author)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`,
		cid, m.ID, m.SessionID, string(m.Role), m.Content, m.CreatedAt, m.Author,
	)
	if err != nil {
		return nil, db.MapError("chat.append_message", err)
	}
	return &m, nil
}

func (s *chatStore) ListMessages(ctx context.Context, sessionID string) ([]model.ChatMessage, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.q(ctx).Query(ctx, `
		SELECT id, session_id, role, content, created_at, author
		  FROM chat_message
		 WHERE company_id = $1 AND session_id = $2
		 ORDER BY created_at ASC`,
		cid, sessionID,
	)
	if err != nil {
		return nil, db.MapError("chat.list_messages", err)
	}
	defer rows.Close()

	out := make([]model.ChatMessage, 0)
	for rows.Next() {
		var (
			m    model.ChatMessage
			role string
		)
		if err := rows.Scan(&m.ID, &m.SessionID, &role, &m.Content, &m.CreatedAt, &m.Author); err != nil {
			return nil, db.MapError("chat.list_messages.scan", err)
		}
		m.Role = model.MessageRole(role)
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, db.MapError("chat.list_messages.rows", err)
	}
	return out, nil
}

func (s *chatStore) UpdateMessage(ctx context.Context, sessionID, messageID, content string) error {
	cid, err := s.company(ctx)
	if err != nil {
		return err
	}
	_, err = s.q(ctx).Exec(ctx, `
		UPDATE chat_message
		   SET content = $4
		 WHERE company_id = $1 AND session_id = $2 AND id = $3`,
		cid, sessionID, messageID, content,
	)
	return db.MapError("chat.update_message", err)
}

func (s *chatStore) AppendEvent(ctx context.Context, e model.AgentEvent) (int64, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return 0, err
	}
	var id int64
	err = s.q(ctx).QueryRow(ctx, `
		INSERT INTO agent_event (company_id, session_id, message_id, seq, type, payload, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING id`,
		cid, e.SessionID, e.MessageID, e.Seq, string(e.Type), e.Payload, utc(e.CreatedAt),
	).Scan(&id)
	if err != nil {
		return 0, db.MapError("chat.append_event", err)
	}
	return id, nil
}

func (s *chatStore) ListEvents(ctx context.Context, sessionID string) ([]model.AgentEvent, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.q(ctx).Query(ctx, `
		SELECT id, session_id, message_id, seq, type, payload, created_at
		  FROM agent_event
		 WHERE company_id = $1 AND session_id = $2
		 ORDER BY created_at ASC, seq ASC, id ASC`,
		cid, sessionID,
	)
	if err != nil {
		return nil, db.MapError("chat.list_events", err)
	}
	defer rows.Close()
	return scanAgentEvents(rows)
}

func (s *chatStore) ListEventsAfter(ctx context.Context, sessionID string, afterID int64, limit int) ([]model.AgentEvent, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	limit = clampLimit(limit, 500, 1000)
	rows, err := s.q(ctx).Query(ctx, `
		SELECT id, session_id, message_id, seq, type, payload, created_at
		  FROM agent_event
		 WHERE company_id = $1 AND session_id = $2 AND id > $3
		 ORDER BY id ASC
		 LIMIT $4`,
		cid, sessionID, afterID, limit,
	)
	if err != nil {
		return nil, db.MapError("chat.list_events_after", err)
	}
	defer rows.Close()
	return scanAgentEvents(rows)
}

func scanChatSession(row pgx.Row) (model.ChatSession, error) {
	var (
		cs        model.ChatSession
		agentType string
		status    string
	)
	if err := row.Scan(
		&cs.ID, &cs.Title, &agentType, &cs.AgentSessionID, &cs.WorkspaceDir, &cs.AgentID,
		&status, &cs.CreatedAt, &cs.UpdatedAt, &cs.Model, &cs.Reason, &cs.CLIRestarts,
	); err != nil {
		return model.ChatSession{}, err
	}
	cs.AgentType = model.AgentType(agentType)
	cs.Status = model.SessionStatus(status)
	return cs, nil
}

func scanChatSessions(rows pgx.Rows) ([]model.ChatSession, error) {
	out := make([]model.ChatSession, 0)
	for rows.Next() {
		cs, err := scanChatSession(rows)
		if err != nil {
			return nil, db.MapError("chat.list_sessions.scan", err)
		}
		out = append(out, cs)
	}
	if err := rows.Err(); err != nil {
		return nil, db.MapError("chat.list_sessions.rows", err)
	}
	return out, nil
}

func scanAgentEvents(rows pgx.Rows) ([]model.AgentEvent, error) {
	out := make([]model.AgentEvent, 0)
	for rows.Next() {
		var (
			e   model.AgentEvent
			typ string
		)
		if err := rows.Scan(
			&e.ID, &e.SessionID, &e.MessageID, &e.Seq, &typ, &e.Payload, &e.CreatedAt,
		); err != nil {
			return nil, db.MapError("chat.events.scan", err)
		}
		e.Type = model.AgentEventType(typ)
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, db.MapError("chat.events.rows", err)
	}
	return out, nil
}
