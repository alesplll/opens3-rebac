package user

import (
	"context"
	"time"

	sq "github.com/Masterminds/squirrel"
	domainerrors "github.com/alesplll/grask/services/users/internal/errors/domain_errors"
	"github.com/alesplll/grask/shared/pkg/go-kit/client/db"
)

func (r *repo) UpdatePassword(ctx context.Context, id string, hashedPassword string) error {
	builder := sq.Update(usersTableName).
		PlaceholderFormat(sq.Dollar).
		Set(passwordColumn, hashedPassword).
		Set(updatedAtColumn, time.Now()).
		Where(sq.Eq{idColumn: id})

	query, args, err := builder.ToSql()
	if err != nil {
		return err
	}

	q := db.Query{
		Name:     "user_repository:UpdatePassword",
		QueryRaw: query,
	}

	result, err := r.db.DB().ExecContext(ctx, q, args...)
	if err != nil {
		return err
	}
	rowsAffected := result.RowsAffected()
	if rowsAffected == 0 {
		return domainerrors.ErrUserNotFound
	}
	return err
}

func (r *repo) LogPassword(ctx context.Context, id string, ip_address string) error {
	builder := sq.Insert(passwordLogsTableName).
		PlaceholderFormat(sq.Dollar).
		Columns(passwordLogsUserIdColumn, passwordLogsIpAddressColumn).
		Values(id, ip_address)

	query, args, err := builder.ToSql()
	if err != nil {
		return err
	}

	q := db.Query{
		Name:     "user_repository:LogPassword",
		QueryRaw: query,
	}

	_, err = r.db.DB().ExecContext(ctx, q, args...)
	if err != nil {
		return err
	}

	return nil
}
