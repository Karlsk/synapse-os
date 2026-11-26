package eventbus

// CompanyStarted is published once per enabled company on startup or newly
// provisioned tenant bootstrap.
type CompanyStarted struct {
	CompanyID string
}

// IntegrationChanged is published when an administrator saves enterprise
// integration settings ("feishu" or "dingtalk").
type IntegrationChanged struct {
	Key string // feishu | dingtalk
}

// DefaultModelChanged is published to administrators when the default model
// fails over or recovers.
type DefaultModelChanged struct {
	DefaultModel string
	InUse        string
	Down         bool
	Reason       string
}

// NoticeIgnored is published when an employee ignores a home notice so owning
// modules can reconcile related state.
type NoticeIgnored struct {
	Owner    string
	LinkType string
	LinkID   string
}
