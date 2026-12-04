package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/Karlsk/synapse-os/internal/core/model"
	"github.com/Karlsk/synapse-os/internal/core/store"
	"github.com/Karlsk/synapse-os/internal/infra/db"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"
)

var (
	_ store.TaskModelChoiceStore = (*taskModelChoiceStore)(nil)
	_ store.UsageStore           = (*usageStore)(nil)
	_ store.TurnTimingStore      = (*turnTimingStore)(nil)
)

// ==================== 7. TaskModelChoiceStore [TENANT] ====================

type taskModelChoiceStore struct {
	baseStore
}

// NewTaskModelChoiceStore constructs a tenant-scoped PostgreSQL TaskModelChoiceStore.
func NewTaskModelChoiceStore(pool *pgxpool.Pool) store.TaskModelChoiceStore {
	return &taskModelChoiceStore{baseStore: baseStore{pool: pool}}
}

func (s *taskModelChoiceStore) Save(ctx context.Context, c model.TaskModelChoice) error {
	cid, err := s.company(ctx)
	if err != nil {
		return err
	}
	_, err = s.q(ctx).Exec(ctx, `
		INSERT INTO task_model_choice (
			company_id, task_id, seq, decided_by, difficulty, tier,
			model, cli, judge, candidates, reasoning, created_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)`,
		cid, c.TaskID, c.Seq, c.By, c.Difficulty, c.Tier,
		c.Model, c.CLI, c.Judge, c.Candidates, c.Reasoning, utc(c.CreatedAt),
	)
	return db.MapError("task_model_choice.save", err)
}

func (s *taskModelChoiceStore) List(ctx context.Context, taskID string) ([]model.TaskModelChoice, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.q(ctx).Query(ctx, `
		SELECT task_id, seq, decided_by, difficulty, tier,
		       model, cli, judge, candidates, reasoning, created_at
		  FROM task_model_choice
		 WHERE company_id = $1 AND task_id = $2
		 ORDER BY seq ASC`,
		cid, taskID,
	)
	if err != nil {
		return nil, db.MapError("task_model_choice.list", err)
	}
	defer rows.Close()

	out := make([]model.TaskModelChoice, 0)
	for rows.Next() {
		var c model.TaskModelChoice
		if err := rows.Scan(
			&c.TaskID, &c.Seq, &c.By, &c.Difficulty, &c.Tier,
			&c.Model, &c.CLI, &c.Judge, &c.Candidates, &c.Reasoning, &c.CreatedAt,
		); err != nil {
			return nil, db.MapError("task_model_choice.list.scan", err)
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, db.MapError("task_model_choice.list.rows", err)
	}
	return out, nil
}

// ==================== 8. UsageStore [TENANT] ====================

type usageStore struct {
	baseStore
}

// NewUsageStore constructs a tenant-scoped PostgreSQL UsageStore.
func NewUsageStore(pool *pgxpool.Pool) store.UsageStore {
	return &usageStore{baseStore: baseStore{pool: pool}}
}

func decimalToNullableString(d *decimal.Decimal) *string {
	if d == nil {
		return nil
	}
	s := d.StringFixed(6)
	return &s
}

func nullableStringToDecimal(s *string) (*decimal.Decimal, error) {
	if s == nil || *s == "" {
		return nil, nil
	}
	v, err := decimal.NewFromString(*s)
	if err != nil {
		return nil, err
	}
	return &v, nil
}

func (s *usageStore) Save(ctx context.Context, r model.UsageRecord) error {
	cid, err := s.company(ctx)
	if err != nil {
		return err
	}
	_, err = s.q(ctx).Exec(ctx, `
		INSERT INTO token_usage (
			company_id, id, at, user_name, source, agent_id, task_id, session_id, cli, model,
			input_tokens, cache_read, cache_write, cache_write_1h, output_tokens, reasoning,
			cost_usd, cli_cost_usd
		) VALUES (
			$1, $2, $3, $4, $5, $6, $7, $8, $9, $10,
			$11, $12, $13, $14, $15, $16,
			$17, $18
		)`,
		cid, r.ID, utc(r.At), r.User, r.Source, r.AgentID, r.TaskID, r.SessionID, r.CLI, r.Model,
		r.Input, r.CacheRead, r.CacheWrite, r.CacheWrite1h, r.Output, r.Reasoning,
		decimalToNullableString(r.CostUSD), decimalToNullableString(r.CLICostUSD),
	)
	return db.MapError("token_usage.save", err)
}

func (s *usageStore) ForTask(ctx context.Context, taskID string) ([]model.UsageRecord, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	if taskID == "" {
		return []model.UsageRecord{}, nil
	}
	rows, err := s.q(ctx).Query(ctx, `
		SELECT id, at, user_name, source, agent_id, task_id, session_id, cli, model,
		       input_tokens, cache_read, cache_write, cache_write_1h, output_tokens, reasoning,
		       cost_usd::text, cli_cost_usd::text
		  FROM token_usage
		 WHERE company_id = $1 AND task_id <> '' AND task_id = $2
		 ORDER BY at ASC`,
		cid, taskID,
	)
	if err != nil {
		return nil, db.MapError("token_usage.for_task", err)
	}
	defer rows.Close()
	return scanUsageRecords(rows)
}

func (s *usageStore) Between(ctx context.Context, userID string, from, to time.Time) ([]model.UsageRecord, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	var rows pgx.Rows
	if userID == "" {
		rows, err = s.q(ctx).Query(ctx, `
			SELECT id, at, user_name, source, agent_id, task_id, session_id, cli, model,
			       input_tokens, cache_read, cache_write, cache_write_1h, output_tokens, reasoning,
			       cost_usd::text, cli_cost_usd::text
			  FROM token_usage
			 WHERE company_id = $1 AND at >= $2 AND at < $3
			 ORDER BY at ASC`,
			cid, utcExact(from), utcExact(to),
		)
	} else {
		rows, err = s.q(ctx).Query(ctx, `
			SELECT id, at, user_name, source, agent_id, task_id, session_id, cli, model,
			       input_tokens, cache_read, cache_write, cache_write_1h, output_tokens, reasoning,
			       cost_usd::text, cli_cost_usd::text
			  FROM token_usage
			 WHERE company_id = $1 AND at >= $2 AND at < $3 AND user_name = $4
			 ORDER BY at ASC`,
			cid, utcExact(from), utcExact(to), userID,
		)
	}
	if err != nil {
		return nil, db.MapError("token_usage.between", err)
	}
	defer rows.Close()
	return scanUsageRecords(rows)
}

func scanUsageRecords(rows pgx.Rows) ([]model.UsageRecord, error) {
	out := make([]model.UsageRecord, 0)
	for rows.Next() {
		var (
			r          model.UsageRecord
			costStr    *string
			cliCostStr *string
		)
		if err := rows.Scan(
			&r.ID, &r.At, &r.User, &r.Source, &r.AgentID, &r.TaskID, &r.SessionID, &r.CLI, &r.Model,
			&r.Input, &r.CacheRead, &r.CacheWrite, &r.CacheWrite1h, &r.Output, &r.Reasoning,
			&costStr, &cliCostStr,
		); err != nil {
			return nil, db.MapError("token_usage.scan", err)
		}
		var err error
		r.CostUSD, err = nullableStringToDecimal(costStr)
		if err != nil {
			return nil, fmt.Errorf("token_usage.scan cost_usd: %w", err)
		}
		r.CLICostUSD, err = nullableStringToDecimal(cliCostStr)
		if err != nil {
			return nil, fmt.Errorf("token_usage.scan cli_cost_usd: %w", err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, db.MapError("token_usage.rows", err)
	}
	return out, nil
}

// ==================== 9. TurnTimingStore [TENANT] ====================

type turnTimingStore struct {
	baseStore
}

// NewTurnTimingStore constructs a tenant-scoped PostgreSQL TurnTimingStore.
func NewTurnTimingStore(pool *pgxpool.Pool) store.TurnTimingStore {
	return &turnTimingStore{baseStore: baseStore{pool: pool}}
}

func (s *turnTimingStore) Save(ctx context.Context, t model.TurnTiming) error {
	cid, err := s.company(ctx)
	if err != nil {
		return err
	}
	tools := t.Tools
	if tools == nil {
		tools = []model.ToolTime{}
	}
	toolsJSON, err := json.Marshal(tools)
	if err != nil {
		return fmt.Errorf("turn_timing.save marshal tools: %w", err)
	}
	_, err = s.q(ctx).Exec(ctx, `
		INSERT INTO turn_timing (
			company_id, message_id, session_id, label, started_at, finished_at,
			prep_ms, startup_ms, model_ms, tools_ms, output_ms, retry_ms, save_ms,
			attempts, tools
		) VALUES (
			$1, $2, $3, $4, $5, $6,
			$7, $8, $9, $10, $11, $12, $13,
			$14, $15::jsonb
		)
		ON CONFLICT (company_id, message_id) DO UPDATE SET
			session_id  = EXCLUDED.session_id,
			label       = EXCLUDED.label,
			started_at  = EXCLUDED.started_at,
			finished_at = EXCLUDED.finished_at,
			prep_ms     = EXCLUDED.prep_ms,
			startup_ms  = EXCLUDED.startup_ms,
			model_ms    = EXCLUDED.model_ms,
			tools_ms    = EXCLUDED.tools_ms,
			output_ms   = EXCLUDED.output_ms,
			retry_ms    = EXCLUDED.retry_ms,
			save_ms     = EXCLUDED.save_ms,
			attempts    = EXCLUDED.attempts,
			tools       = EXCLUDED.tools`,
		cid, t.MessageID, t.SessionID, t.Label, utc(t.StartedAt), utc(t.FinishedAt),
		t.PrepMs, t.StartupMs, t.ModelMs, t.ToolsMs, t.OutputMs, t.RetryMs, t.SaveMs,
		t.Attempts, string(toolsJSON),
	)
	return db.MapError("turn_timing.save", err)
}

func (s *turnTimingStore) ForSessions(ctx context.Context, sessionIDs []string) ([]model.TurnTiming, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	if len(sessionIDs) == 0 {
		return []model.TurnTiming{}, nil
	}
	rows, err := s.q(ctx).Query(ctx, `
		SELECT message_id, session_id, label, started_at, finished_at,
		       prep_ms, startup_ms, model_ms, tools_ms, output_ms, retry_ms, save_ms,
		       attempts, tools
		  FROM turn_timing
		 WHERE company_id = $1 AND session_id = ANY($2::text[])
		 ORDER BY started_at ASC`,
		cid, sessionIDs,
	)
	if err != nil {
		return nil, db.MapError("turn_timing.for_sessions", err)
	}
	defer rows.Close()

	out := make([]model.TurnTiming, 0)
	for rows.Next() {
		var (
			t        model.TurnTiming
			toolsRaw []byte
		)
		if err := rows.Scan(
			&t.MessageID, &t.SessionID, &t.Label, &t.StartedAt, &t.FinishedAt,
			&t.PrepMs, &t.StartupMs, &t.ModelMs, &t.ToolsMs, &t.OutputMs, &t.RetryMs, &t.SaveMs,
			&t.Attempts, &toolsRaw,
		); err != nil {
			return nil, db.MapError("turn_timing.for_sessions.scan", err)
		}
		if len(toolsRaw) == 0 {
			t.Tools = []model.ToolTime{}
		} else {
			var tools []model.ToolTime
			if err := json.Unmarshal(toolsRaw, &tools); err != nil {
				return nil, fmt.Errorf("turn_timing.for_sessions unmarshal tools: %w", err)
			}
			if tools == nil {
				tools = []model.ToolTime{}
			}
			t.Tools = tools
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, db.MapError("turn_timing.for_sessions.rows", err)
	}
	return out, nil
}
