package postgres

import (
	"github.com/Karlsk/synapse-os/internal/core/store"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Stores aggregates the L0 TxManager and all 38 PostgreSQL 17 Store implementations
// for explicit, reflection-free wiring in L6 cmd/synapse-server/wire.go.
type Stores struct {
	Tx                  store.TxManager
	Company             store.CompanyStore
	Session             store.SessionStore
	User                store.UserStore
	Org                 store.OrgStore
	SystemSetting       store.SystemSettingStore
	Connector           store.ConnectorStore
	ConnectorCredential store.ConnectorCredentialStore
	ModelProvider       store.ModelProviderStore
	ProviderCredential  store.ProviderCredentialStore
	Project             store.ProjectStore
	ProjectItem         store.ProjectItemStore
	WorkFile            store.WorkFileStore
	FileFolder          store.FileFolderStore
	Skill               store.SkillStore
	SkillDeletion       store.SkillDeletionStore
	TaskModelChoice     store.TaskModelChoiceStore
	Usage               store.UsageStore
	TurnTiming          store.TurnTimingStore
	Agent               store.AgentStore
	AgentMember         store.AgentMemberStore
	AgentInvite         store.AgentInviteStore
	AgentParent         store.AgentParentStore
	AgentMemory         store.AgentMemoryStateStore
	AgentLog            store.AgentLogStore
	Chat                store.ChatStore
	Task                store.TaskStore
	TaskPhase           store.TaskPhaseStore
	TaskRunState        store.TaskRunStateStore
	TaskAgent           store.TaskAgentStore
	TaskLink            store.TaskLinkStore
	TaskTag             store.TaskTagStore
	Automation          store.AutomationStore
	SuperAgentState     store.SuperAgentStateStore
	SuperAgentWork      store.SuperAgentWorkStore
	InboxEvent          store.InboxEventStore
	InboxTodo           store.InboxTodoStore
	EventSource         store.EventSourceStore
	Notice              store.NoticeStore
}

// NewStores wires all 38 PostgreSQL 17 Store implementations on top of the L0
// internal/infra/db connection pool and TxManager. Panics on nil dependencies.
func NewStores(pool *pgxpool.Pool, tx store.TxManager) *Stores {
	if pool == nil {
		panic("postgres.NewStores: nil pgxpool.Pool")
	}
	if tx == nil {
		panic("postgres.NewStores: nil store.TxManager")
	}
	return &Stores{
		Tx:                  tx,
		Company:             NewCompanyStore(pool),
		Session:             NewSessionStore(pool),
		User:                NewUserStore(pool),
		Org:                 NewOrgStore(pool, tx),
		SystemSetting:       NewSystemSettingStore(pool),
		Connector:           NewConnectorStore(pool),
		ConnectorCredential: NewConnectorCredentialStore(pool),
		ModelProvider:       NewModelProviderStore(pool),
		ProviderCredential:  NewProviderCredentialStore(pool),
		Project:             NewProjectStore(pool),
		ProjectItem:         NewProjectItemStore(pool),
		WorkFile:            NewWorkFileStore(pool),
		FileFolder:          NewFileFolderStore(pool),
		Skill:               NewSkillStore(pool),
		SkillDeletion:       NewSkillDeletionStore(pool),
		TaskModelChoice:     NewTaskModelChoiceStore(pool),
		Usage:               NewUsageStore(pool),
		TurnTiming:          NewTurnTimingStore(pool),
		Agent:               NewAgentStore(pool),
		AgentMember:         NewAgentMemberStore(pool),
		AgentInvite:         NewAgentInviteStore(pool),
		AgentParent:         NewAgentParentStore(pool),
		AgentMemory:         NewAgentMemoryStateStore(pool),
		AgentLog:            NewAgentLogStore(pool),
		Chat:                NewChatStore(pool),
		Task:                NewTaskStore(pool),
		TaskPhase:           NewTaskPhaseStore(pool),
		TaskRunState:        NewTaskRunStateStore(pool),
		TaskAgent:           NewTaskAgentStore(pool),
		TaskLink:            NewTaskLinkStore(pool),
		TaskTag:             NewTaskTagStore(pool),
		Automation:          NewAutomationStore(pool),
		SuperAgentState:     NewSuperAgentStateStore(pool),
		SuperAgentWork:      NewSuperAgentWorkStore(pool),
		InboxEvent:          NewInboxEventStore(pool),
		InboxTodo:           NewInboxTodoStore(pool),
		EventSource:         NewEventSourceStore(pool),
		Notice:              NewNoticeStore(pool),
	}
}
