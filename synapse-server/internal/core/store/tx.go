// Package store defines persistence port interfaces and the cross-store
// transaction boundary without depending on any database driver.
package store

import "context"

// TxManager manages atomic transaction boundaries propagated implicitly via
// context.Context. Its signature is identical to internal/infra/db.TxManager.
type TxManager interface {
	WithinTx(ctx context.Context, fn func(ctx context.Context) error) error
	WithinReadOnlyTx(ctx context.Context, fn func(ctx context.Context) error) error
}
