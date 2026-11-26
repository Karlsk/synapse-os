package spi

import "context"

// OwnerTransferSummary reports counts of company assets transferred when an
// employee leaves or changes ownership.
type OwnerTransferSummary struct {
	AgentsTransferred      int
	TasksTransferred       int
	AutomationsTransferred int
}

// OwnerTransferHook is a Phase-2 extension hook for employee offboarding asset
// handoff (V1 defaults to a no-op implementation).
type OwnerTransferHook interface {
	TransferOwnership(ctx context.Context, fromUserID, toUserID string) (*OwnerTransferSummary, error)
	OnUserDisabled(ctx context.Context, userID string) error
	OnUserDeleted(ctx context.Context, userID string) error
}

// LicenseQuotaHook is a commercial licensing extension hook enforcing maximum
// tenant and seat limits (V1 defaults to a no-op implementation).
type LicenseQuotaHook interface {
	CheckCanProvisionOrg(ctx context.Context, currentOrgs int) error
	CheckCanAddUser(ctx context.Context, companyID string, companyUsers int, totalUsers int) error
}
