package postgres

import (
	"bytes"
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
	_ store.SuperAgentStateStore = (*superAgentStateStore)(nil)
	_ store.SuperAgentWorkStore  = (*superAgentWorkStore)(nil)
	_ store.InboxEventStore      = (*inboxEventStore)(nil)
	_ store.InboxTodoStore       = (*inboxTodoStore)(nil)
	_ store.EventSourceStore     = (*eventSourceStore)(nil)
	_ store.NoticeStore          = (*noticeStore)(nil)
)

// ==================== 1. SuperAgentStateStore [TENANT] ====================

type superAgentStateStore struct {
	baseStore
}

// NewSuperAgentStateStore constructs a tenant-scoped PostgreSQL SuperAgentStateStore.
func NewSuperAgentStateStore(pool *pgxpool.Pool) store.SuperAgentStateStore {
	return &superAgentStateStore{baseStore: baseStore{pool: pool}}
}

func (s *superAgentStateStore) List(ctx context.Context) ([]model.SuperAgentState, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.q(ctx).Query(ctx, `
		SELECT owner, agent_id, processed_until, plan_id, plan_status, plan_json, updated_at
		  FROM superagent_state
		 WHERE company_id = $1
		 ORDER BY updated_at DESC`,
		cid,
	)
	if err != nil {
		return nil, db.MapError("superagent_state.list", err)
	}
	defer rows.Close()

	out := make([]model.SuperAgentState, 0)
	for rows.Next() {
		st, err := scanSuperAgentState(rows)
		if err != nil {
			return nil, db.MapError("superagent_state.list.scan", err)
		}
		out = append(out, st)
	}
	if err := rows.Err(); err != nil {
		return nil, db.MapError("superagent_state.list.rows", err)
	}
	return out, nil
}

func (s *superAgentStateStore) Find(ctx context.Context, owner string) (*model.SuperAgentState, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	row := s.q(ctx).QueryRow(ctx, `
		SELECT owner, agent_id, processed_until, plan_id, plan_status, plan_json, updated_at
		  FROM superagent_state
		 WHERE company_id = $1 AND owner = $2`,
		cid, owner,
	)
	st, err := scanSuperAgentState(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, db.MapError("superagent_state.find", err)
	}
	return &st, nil
}

func (s *superAgentStateStore) Save(ctx context.Context, st model.SuperAgentState) (*model.SuperAgentState, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	st.ProcessedUntil = utcPtr(st.ProcessedUntil)
	st.UpdatedAt = utc(st.UpdatedAt)
	var planJSON *string
	if trimmed := bytes.TrimSpace(st.PlanJSON); len(trimmed) > 0 {
		v := string(trimmed)
		planJSON = &v
		st.PlanJSON = trimmed
	} else {
		st.PlanJSON = nil
	}
	_, err = s.q(ctx).Exec(ctx, `
		INSERT INTO superagent_state (
			company_id, owner, agent_id, processed_until, plan_id, plan_status, plan_json, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7::jsonb, $8)
		ON CONFLICT (company_id, owner) DO UPDATE SET
			agent_id        = EXCLUDED.agent_id,
			processed_until = EXCLUDED.processed_until,
			plan_id         = EXCLUDED.plan_id,
			plan_status     = EXCLUDED.plan_status,
			plan_json       = EXCLUDED.plan_json,
			updated_at      = EXCLUDED.updated_at`,
		cid, st.Owner, st.AgentID, st.ProcessedUntil, st.PlanID, st.PlanStatus, planJSON, st.UpdatedAt,
	)
	if err != nil {
		return nil, db.MapError("superagent_state.save", err)
	}
	return &st, nil
}

func scanSuperAgentState(row pgx.Row) (model.SuperAgentState, error) {
	var st model.SuperAgentState
	if err := row.Scan(
		&st.Owner, &st.AgentID, &st.ProcessedUntil, &st.PlanID, &st.PlanStatus, &st.PlanJSON, &st.UpdatedAt,
	); err != nil {
		return model.SuperAgentState{}, err
	}
	return st, nil
}

// ==================== 2. SuperAgentWorkStore [TENANT] ====================

type superAgentWorkStore struct {
	baseStore
}

// NewSuperAgentWorkStore constructs a tenant-scoped PostgreSQL SuperAgentWorkStore.
func NewSuperAgentWorkStore(pool *pgxpool.Pool) store.SuperAgentWorkStore {
	return &superAgentWorkStore{baseStore: baseStore{pool: pool}}
}

func (s *superAgentWorkStore) List(ctx context.Context, owner string) ([]model.SuperAgentWork, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.q(ctx).Query(ctx, `
		SELECT task_id, owner, plan_id, title, member_id, member_name, status,
		       summary, assigned_at, finished_at, updated_at, message_id
		  FROM superagent_work
		 WHERE company_id = $1 AND owner = $2
		 ORDER BY assigned_at DESC`,
		cid, owner,
	)
	if err != nil {
		return nil, db.MapError("superagent_work.list", err)
	}
	defer rows.Close()

	out := make([]model.SuperAgentWork, 0)
	for rows.Next() {
		w, err := scanSuperAgentWork(rows)
		if err != nil {
			return nil, db.MapError("superagent_work.list.scan", err)
		}
		out = append(out, w)
	}
	if err := rows.Err(); err != nil {
		return nil, db.MapError("superagent_work.list.rows", err)
	}
	return out, nil
}

func (s *superAgentWorkStore) Find(ctx context.Context, taskID string) (*model.SuperAgentWork, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	row := s.q(ctx).QueryRow(ctx, `
		SELECT task_id, owner, plan_id, title, member_id, member_name, status,
		       summary, assigned_at, finished_at, updated_at, message_id
		  FROM superagent_work
		 WHERE company_id = $1 AND task_id = $2`,
		cid, taskID,
	)
	w, err := scanSuperAgentWork(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, db.MapError("superagent_work.find", err)
	}
	return &w, nil
}

func (s *superAgentWorkStore) Save(ctx context.Context, w model.SuperAgentWork) (*model.SuperAgentWork, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	w.AssignedAt = utc(w.AssignedAt)
	w.FinishedAt = utcPtr(w.FinishedAt)
	w.UpdatedAt = utc(w.UpdatedAt)
	_, err = s.q(ctx).Exec(ctx, `
		INSERT INTO superagent_work (
			company_id, task_id, owner, plan_id, title, member_id, member_name,
			status, summary, assigned_at, finished_at, updated_at, message_id
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
		ON CONFLICT (company_id, task_id) DO UPDATE SET
			owner       = EXCLUDED.owner,
			plan_id     = EXCLUDED.plan_id,
			title       = EXCLUDED.title,
			member_id   = EXCLUDED.member_id,
			member_name = EXCLUDED.member_name,
			status      = EXCLUDED.status,
			summary     = EXCLUDED.summary,
			assigned_at = EXCLUDED.assigned_at,
			finished_at = EXCLUDED.finished_at,
			updated_at  = EXCLUDED.updated_at,
			message_id  = EXCLUDED.message_id`,
		cid, w.TaskID, w.Owner, w.PlanID, w.Title, w.MemberID, w.MemberName,
		w.Status, w.Summary, w.AssignedAt, w.FinishedAt, w.UpdatedAt, w.MessageID,
	)
	if err != nil {
		return nil, db.MapError("superagent_work.save", err)
	}
	return &w, nil
}

func (s *superAgentWorkStore) AppendEvent(ctx context.Context, e model.SuperAgentWorkEvent) error {
	cid, err := s.company(ctx)
	if err != nil {
		return err
	}
	_, err = s.q(ctx).Exec(ctx, `
		INSERT INTO superagent_work_event (company_id, id, task_id, owner, kind, detail, at_time)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`,
		cid, e.ID, e.TaskID, e.Owner, e.Kind, e.Detail, utc(e.At),
	)
	return db.MapError("superagent_work_event.append", err)
}

func (s *superAgentWorkStore) Events(ctx context.Context, taskID string) ([]model.SuperAgentWorkEvent, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.q(ctx).Query(ctx, `
		SELECT id, task_id, owner, kind, detail, at_time
		  FROM superagent_work_event
		 WHERE company_id = $1 AND task_id = $2
		 ORDER BY at_time ASC`,
		cid, taskID,
	)
	if err != nil {
		return nil, db.MapError("superagent_work_event.list", err)
	}
	defer rows.Close()

	out := make([]model.SuperAgentWorkEvent, 0)
	for rows.Next() {
		var e model.SuperAgentWorkEvent
		if err := rows.Scan(&e.ID, &e.TaskID, &e.Owner, &e.Kind, &e.Detail, &e.At); err != nil {
			return nil, db.MapError("superagent_work_event.list.scan", err)
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, db.MapError("superagent_work_event.list.rows", err)
	}
	return out, nil
}

func scanSuperAgentWork(row pgx.Row) (model.SuperAgentWork, error) {
	var w model.SuperAgentWork
	if err := row.Scan(
		&w.TaskID, &w.Owner, &w.PlanID, &w.Title, &w.MemberID, &w.MemberName, &w.Status,
		&w.Summary, &w.AssignedAt, &w.FinishedAt, &w.UpdatedAt, &w.MessageID,
	); err != nil {
		return model.SuperAgentWork{}, err
	}
	return w, nil
}

// ==================== 3. InboxEventStore [TENANT] ====================

type inboxEventStore struct {
	baseStore
}

// NewInboxEventStore constructs a tenant-scoped PostgreSQL InboxEventStore.
func NewInboxEventStore(pool *pgxpool.Pool) store.InboxEventStore {
	return &inboxEventStore{baseStore: baseStore{pool: pool}}
}

// InsertIfAbsent deduplicates redelivered IM messages atomically via ON CONFLICT DO NOTHING.
func (s *inboxEventStore) InsertIfAbsent(ctx context.Context, e model.InboxEvent) (bool, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return false, err
	}
	tag, err := s.q(ctx).Exec(ctx, `
		INSERT INTO inbox_event (
			company_id, id, owner, source, external_id, chat_id, chat_name, chat_type,
			thread_id, sender_id, sender_name, text, mentions_me, raw, priority,
			triage_reason, processed, handling, occurred_at, received_at, updated_at
		) VALUES (
			$1, $2, $3, $4, $5, $6, $7, $8,
			$9, $10, $11, $12, $13, $14, $15,
			$16, $17, $18, $19, $20, $21
		)
		ON CONFLICT (company_id, id) DO NOTHING`,
		cid, e.ID, e.Owner, e.Source, e.ExternalID, e.ChatID, e.ChatName, e.ChatType,
		e.ThreadID, e.SenderID, e.SenderName, e.Text, e.MentionsMe, e.Raw, string(e.Priority),
		e.TriageReason, e.Processed, e.Handling, utcPtr(e.OccurredAt), utc(e.ReceivedAt), utc(e.UpdatedAt),
	)
	if err != nil {
		return false, db.MapError("inbox_event.insert_if_absent", err)
	}
	return tag.RowsAffected() == 1, nil
}

func (s *inboxEventStore) Update(ctx context.Context, e model.InboxEvent) error {
	cid, err := s.company(ctx)
	if err != nil {
		return err
	}
	_, err = s.q(ctx).Exec(ctx, `
		INSERT INTO inbox_event (
			company_id, id, owner, source, external_id, chat_id, chat_name, chat_type,
			thread_id, sender_id, sender_name, text, mentions_me, raw, priority,
			triage_reason, processed, handling, occurred_at, received_at, updated_at
		) VALUES (
			$1, $2, $3, $4, $5, $6, $7, $8,
			$9, $10, $11, $12, $13, $14, $15,
			$16, $17, $18, $19, $20, $21
		)
		ON CONFLICT (company_id, id) DO UPDATE SET
			owner         = EXCLUDED.owner,
			source        = EXCLUDED.source,
			external_id   = EXCLUDED.external_id,
			chat_id       = EXCLUDED.chat_id,
			chat_name     = EXCLUDED.chat_name,
			chat_type     = EXCLUDED.chat_type,
			thread_id     = EXCLUDED.thread_id,
			sender_id     = EXCLUDED.sender_id,
			sender_name   = EXCLUDED.sender_name,
			text          = EXCLUDED.text,
			mentions_me   = EXCLUDED.mentions_me,
			raw           = EXCLUDED.raw,
			priority      = EXCLUDED.priority,
			triage_reason = EXCLUDED.triage_reason,
			processed     = EXCLUDED.processed,
			handling      = EXCLUDED.handling,
			occurred_at   = EXCLUDED.occurred_at,
			received_at   = EXCLUDED.received_at,
			updated_at    = EXCLUDED.updated_at`,
		cid, e.ID, e.Owner, e.Source, e.ExternalID, e.ChatID, e.ChatName, e.ChatType,
		e.ThreadID, e.SenderID, e.SenderName, e.Text, e.MentionsMe, e.Raw, string(e.Priority),
		e.TriageReason, e.Processed, e.Handling, utcPtr(e.OccurredAt), utc(e.ReceivedAt), utc(e.UpdatedAt),
	)
	return db.MapError("inbox_event.update", err)
}

func (s *inboxEventStore) Pending(ctx context.Context, owner string, priority model.EventPriority, limit int) ([]model.InboxEvent, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	limit = clampLimit(limit, 100, 1000)
	rows, err := s.q(ctx).Query(ctx, `
		SELECT id, owner, source, external_id, chat_id, chat_name, chat_type,
		       thread_id, sender_id, sender_name, text, mentions_me, raw, priority,
		       triage_reason, processed, handling, occurred_at, received_at, updated_at
		  FROM inbox_event
		 WHERE company_id = $1 AND owner = $2 AND priority = $3 AND processed = FALSE
		 ORDER BY received_at ASC
		 LIMIT $4`,
		cid, owner, string(priority), limit,
	)
	if err != nil {
		return nil, db.MapError("inbox_event.pending", err)
	}
	defer rows.Close()
	return scanInboxEvents(rows)
}

func (s *inboxEventStore) Recent(ctx context.Context, owner string, limit int) ([]model.InboxEvent, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	limit = clampLimit(limit, 100, 1000)
	rows, err := s.q(ctx).Query(ctx, `
		SELECT id, owner, source, external_id, chat_id, chat_name, chat_type,
		       thread_id, sender_id, sender_name, text, mentions_me, raw, priority,
		       triage_reason, processed, handling, occurred_at, received_at, updated_at
		  FROM inbox_event
		 WHERE company_id = $1 AND owner = $2
		 ORDER BY received_at DESC
		 LIMIT $3`,
		cid, owner, limit,
	)
	if err != nil {
		return nil, db.MapError("inbox_event.recent", err)
	}
	defer rows.Close()
	return scanInboxEvents(rows)
}

func (s *inboxEventStore) FindEvent(ctx context.Context, id string) (*model.InboxEvent, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	row := s.q(ctx).QueryRow(ctx, `
		SELECT id, owner, source, external_id, chat_id, chat_name, chat_type,
		       thread_id, sender_id, sender_name, text, mentions_me, raw, priority,
		       triage_reason, processed, handling, occurred_at, received_at, updated_at
		  FROM inbox_event
		 WHERE company_id = $1 AND id = $2`,
		cid, id,
	)
	e, err := scanInboxEvent(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, db.MapError("inbox_event.find", err)
	}
	return &e, nil
}

func (s *inboxEventStore) DeleteBefore(ctx context.Context, cutoff time.Time) (int64, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return 0, err
	}
	tag, err := s.q(ctx).Exec(ctx, `
		DELETE FROM inbox_event
		 WHERE company_id = $1 AND received_at < $2`,
		cid, utcExact(cutoff),
	)
	if err != nil {
		return 0, db.MapError("inbox_event.delete_before", err)
	}
	return tag.RowsAffected(), nil
}

func scanInboxEvent(row pgx.Row) (model.InboxEvent, error) {
	var (
		e   model.InboxEvent
		pri string
	)
	if err := row.Scan(
		&e.ID, &e.Owner, &e.Source, &e.ExternalID, &e.ChatID, &e.ChatName, &e.ChatType,
		&e.ThreadID, &e.SenderID, &e.SenderName, &e.Text, &e.MentionsMe, &e.Raw, &pri,
		&e.TriageReason, &e.Processed, &e.Handling, &e.OccurredAt, &e.ReceivedAt, &e.UpdatedAt,
	); err != nil {
		return model.InboxEvent{}, err
	}
	e.Priority = model.EventPriority(pri)
	return e, nil
}

func scanInboxEvents(rows pgx.Rows) ([]model.InboxEvent, error) {
	out := make([]model.InboxEvent, 0)
	for rows.Next() {
		e, err := scanInboxEvent(rows)
		if err != nil {
			return nil, db.MapError("inbox_event.scan", err)
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, db.MapError("inbox_event.rows", err)
	}
	return out, nil
}

// ==================== 4. InboxTodoStore [TENANT] ====================

type inboxTodoStore struct {
	baseStore
}

// NewInboxTodoStore constructs a tenant-scoped PostgreSQL InboxTodoStore.
func NewInboxTodoStore(pool *pgxpool.Pool) store.InboxTodoStore {
	return &inboxTodoStore{baseStore: baseStore{pool: pool}}
}

func (s *inboxTodoStore) Save(ctx context.Context, t model.InboxTodo) error {
	cid, err := s.company(ctx)
	if err != nil {
		return err
	}
	status := t.Status
	if status == "" {
		status = model.TodoOpen
	}
	_, err = s.q(ctx).Exec(ctx, `
		INSERT INTO inbox_todo (
			company_id, id, owner, title, detail, requester, due, event_ids,
			source, status, task_id, created_at, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
		ON CONFLICT (company_id, id) DO UPDATE SET
			owner      = EXCLUDED.owner,
			title      = EXCLUDED.title,
			detail     = EXCLUDED.detail,
			requester  = EXCLUDED.requester,
			due        = EXCLUDED.due,
			event_ids  = EXCLUDED.event_ids,
			source     = EXCLUDED.source,
			status     = EXCLUDED.status,
			task_id    = EXCLUDED.task_id,
			updated_at = EXCLUDED.updated_at`,
		cid, t.ID, t.Owner, t.Title, t.Detail, t.Requester, t.Due, t.EventIDs,
		t.Source, string(status), t.TaskID, utc(t.CreatedAt), utc(t.UpdatedAt),
	)
	return db.MapError("inbox_todo.save", err)
}

func (s *inboxTodoStore) Find(ctx context.Context, id string) (*model.InboxTodo, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	row := s.q(ctx).QueryRow(ctx, `
		SELECT id, owner, title, detail, requester, due, event_ids,
		       source, status, task_id, created_at, updated_at
		  FROM inbox_todo
		 WHERE company_id = $1 AND id = $2`,
		cid, id,
	)
	t, err := scanInboxTodo(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, db.MapError("inbox_todo.find", err)
	}
	return &t, nil
}

func (s *inboxTodoStore) List(ctx context.Context, owner string) ([]model.InboxTodo, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.q(ctx).Query(ctx, `
		SELECT id, owner, title, detail, requester, due, event_ids,
		       source, status, task_id, created_at, updated_at
		  FROM inbox_todo
		 WHERE company_id = $1 AND owner = $2
		 ORDER BY created_at DESC`,
		cid, owner,
	)
	if err != nil {
		return nil, db.MapError("inbox_todo.list", err)
	}
	defer rows.Close()

	out := make([]model.InboxTodo, 0)
	for rows.Next() {
		t, err := scanInboxTodo(rows)
		if err != nil {
			return nil, db.MapError("inbox_todo.list.scan", err)
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, db.MapError("inbox_todo.list.rows", err)
	}
	return out, nil
}

func scanInboxTodo(row pgx.Row) (model.InboxTodo, error) {
	var (
		t      model.InboxTodo
		status string
	)
	if err := row.Scan(
		&t.ID, &t.Owner, &t.Title, &t.Detail, &t.Requester, &t.Due, &t.EventIDs,
		&t.Source, &status, &t.TaskID, &t.CreatedAt, &t.UpdatedAt,
	); err != nil {
		return model.InboxTodo{}, err
	}
	t.Status = model.InboxTodoStatus(status)
	return t, nil
}

// ==================== 5. EventSourceStore [TENANT] ====================

type eventSourceStore struct {
	baseStore
}

// NewEventSourceStore constructs a tenant-scoped PostgreSQL EventSourceStore.
func NewEventSourceStore(pool *pgxpool.Pool) store.EventSourceStore {
	return &eventSourceStore{baseStore: baseStore{pool: pool}}
}

func (s *eventSourceStore) Find(ctx context.Context, owner, typ string) (*model.EventSource, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	row := s.q(ctx).QueryRow(ctx, `
		SELECT owner, type, app_id, enabled, owner_external_id, bind_code,
		       digest_time, timezone, last_digest_date, last_hourly_at, created_at, updated_at
		  FROM event_source
		 WHERE company_id = $1 AND owner = $2 AND type = $3`,
		cid, owner, typ,
	)
	es, err := scanEventSource(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, db.MapError("event_source.find", err)
	}
	return &es, nil
}

func (s *eventSourceStore) ListEnabled(ctx context.Context, typ string) ([]model.EventSource, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.q(ctx).Query(ctx, `
		SELECT owner, type, app_id, enabled, owner_external_id, bind_code,
		       digest_time, timezone, last_digest_date, last_hourly_at, created_at, updated_at
		  FROM event_source
		 WHERE company_id = $1 AND type = $2 AND enabled = TRUE`,
		cid, typ,
	)
	if err != nil {
		return nil, db.MapError("event_source.list_enabled", err)
	}
	defer rows.Close()
	return scanEventSources(rows)
}

func (s *eventSourceStore) List(ctx context.Context) ([]model.EventSource, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.q(ctx).Query(ctx, `
		SELECT owner, type, app_id, enabled, owner_external_id, bind_code,
		       digest_time, timezone, last_digest_date, last_hourly_at, created_at, updated_at
		  FROM event_source
		 WHERE company_id = $1
		 ORDER BY owner ASC, type ASC`,
		cid,
	)
	if err != nil {
		return nil, db.MapError("event_source.list", err)
	}
	defer rows.Close()
	return scanEventSources(rows)
}

func (s *eventSourceStore) Save(ctx context.Context, es model.EventSource) error {
	cid, err := s.company(ctx)
	if err != nil {
		return err
	}
	digestTime := es.DigestTime
	if digestTime == "" {
		digestTime = "09:00"
	}
	timezone := es.Timezone
	if timezone == "" {
		timezone = "Asia/Shanghai"
	}
	_, err = s.q(ctx).Exec(ctx, `
		INSERT INTO event_source (
			company_id, owner, type, app_id, enabled, owner_external_id, bind_code,
			digest_time, timezone, last_digest_date, last_hourly_at, created_at, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
		ON CONFLICT (company_id, owner, type) DO UPDATE SET
			app_id            = EXCLUDED.app_id,
			enabled           = EXCLUDED.enabled,
			owner_external_id = EXCLUDED.owner_external_id,
			bind_code         = EXCLUDED.bind_code,
			digest_time       = EXCLUDED.digest_time,
			timezone          = EXCLUDED.timezone,
			last_digest_date  = EXCLUDED.last_digest_date,
			last_hourly_at    = EXCLUDED.last_hourly_at,
			updated_at        = EXCLUDED.updated_at`,
		cid, es.Owner, es.Type, es.AppID, es.Enabled, es.OwnerExternalID, es.BindCode,
		digestTime, timezone, es.LastDigestDate, utcPtr(es.LastHourlyAt), utc(es.CreatedAt), utc(es.UpdatedAt),
	)
	return db.MapError("event_source.save", err)
}

func scanEventSource(row pgx.Row) (model.EventSource, error) {
	var es model.EventSource
	if err := row.Scan(
		&es.Owner, &es.Type, &es.AppID, &es.Enabled, &es.OwnerExternalID, &es.BindCode,
		&es.DigestTime, &es.Timezone, &es.LastDigestDate, &es.LastHourlyAt, &es.CreatedAt, &es.UpdatedAt,
	); err != nil {
		return model.EventSource{}, err
	}
	return es, nil
}

func scanEventSources(rows pgx.Rows) ([]model.EventSource, error) {
	out := make([]model.EventSource, 0)
	for rows.Next() {
		es, err := scanEventSource(rows)
		if err != nil {
			return nil, db.MapError("event_source.scan", err)
		}
		out = append(out, es)
	}
	if err := rows.Err(); err != nil {
		return nil, db.MapError("event_source.rows", err)
	}
	return out, nil
}

// ==================== 6. NoticeStore [TENANT] ====================

type noticeStore struct {
	baseStore
}

// NewNoticeStore constructs a tenant-scoped PostgreSQL NoticeStore.
func NewNoticeStore(pool *pgxpool.Pool) store.NoticeStore {
	return &noticeStore{baseStore: baseStore{pool: pool}}
}

// Save upserts on logical unique key (company_id, owner, notice_key), preserving the
// original id and created_at while eliminating concurrent 23505 races.
func (s *noticeStore) Save(ctx context.Context, n model.Notice) error {
	cid, err := s.company(ctx)
	if err != nil {
		return err
	}
	_, err = s.q(ctx).Exec(ctx, `
		INSERT INTO notice (
			company_id, id, owner, notice_key, kind, state, title, body, actor,
			link_type, link_id, created_at, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
		ON CONFLICT (company_id, owner, notice_key) DO UPDATE SET
			kind       = EXCLUDED.kind,
			state      = EXCLUDED.state,
			title      = EXCLUDED.title,
			body       = EXCLUDED.body,
			actor      = EXCLUDED.actor,
			link_type  = EXCLUDED.link_type,
			link_id    = EXCLUDED.link_id,
			updated_at = EXCLUDED.updated_at`,
		cid, n.ID, n.Owner, n.Key, string(n.Kind), string(n.State), n.Title, n.Body, n.Actor,
		n.LinkType, n.LinkID, utc(n.CreatedAt), utc(n.UpdatedAt),
	)
	return db.MapError("notice.save", err)
}

func (s *noticeStore) Find(ctx context.Context, id string) (*model.Notice, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	row := s.q(ctx).QueryRow(ctx, `
		SELECT id, owner, notice_key, kind, state, title, body, actor,
		       link_type, link_id, created_at, updated_at
		  FROM notice
		 WHERE company_id = $1 AND id = $2`,
		cid, id,
	)
	n, err := scanNotice(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, db.MapError("notice.find", err)
	}
	return &n, nil
}

func (s *noticeStore) FindByKey(ctx context.Context, owner, key string) (*model.Notice, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	row := s.q(ctx).QueryRow(ctx, `
		SELECT id, owner, notice_key, kind, state, title, body, actor,
		       link_type, link_id, created_at, updated_at
		  FROM notice
		 WHERE company_id = $1 AND owner = $2 AND notice_key = $3`,
		cid, owner, key,
	)
	n, err := scanNotice(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, db.MapError("notice.find_by_key", err)
	}
	return &n, nil
}

// List returns visible notices for owner ordered newest-first, strictly excluding
// internal TRACK sentinel rows (AbstractJdbcNoticeStore.java:L57-L58).
func (s *noticeStore) List(ctx context.Context, owner string, limit int) ([]model.Notice, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	limit = clampLimit(limit, 50, 1000)
	rows, err := s.q(ctx).Query(ctx, `
		SELECT id, owner, notice_key, kind, state, title, body, actor,
		       link_type, link_id, created_at, updated_at
		  FROM notice
		 WHERE company_id = $1 AND owner = $2 AND kind <> 'TRACK'
		 ORDER BY updated_at DESC
		 LIMIT $3`,
		cid, owner, limit,
	)
	if err != nil {
		return nil, db.MapError("notice.list", err)
	}
	defer rows.Close()

	out := make([]model.Notice, 0)
	for rows.Next() {
		n, err := scanNotice(rows)
		if err != nil {
			return nil, db.MapError("notice.list.scan", err)
		}
		out = append(out, n)
	}
	if err := rows.Err(); err != nil {
		return nil, db.MapError("notice.list.rows", err)
	}
	return out, nil
}

func scanNotice(row pgx.Row) (model.Notice, error) {
	var (
		n     model.Notice
		kind  string
		state string
	)
	if err := row.Scan(
		&n.ID, &n.Owner, &n.Key, &kind, &state, &n.Title, &n.Body, &n.Actor,
		&n.LinkType, &n.LinkID, &n.CreatedAt, &n.UpdatedAt,
	); err != nil {
		return model.Notice{}, err
	}
	n.Kind = model.NoticeKind(kind)
	n.State = model.NoticeState(state)
	return n, nil
}
