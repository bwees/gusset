// Package pgdirect finds the Postgres behind the *sql.DB of the application.
package pgdirect

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
)

// Config is the configuration of a new connection to the same database. LISTEN needs one that is not in the pool.
func Config(ctx context.Context, db *sql.DB) (config *pgx.ConnConfig, err error) {
	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	err = conn.Raw(func(raw any) error {
		c, ok := raw.(*stdlib.Conn)
		if !ok {
			return fmt.Errorf("the *sql.DB must have the driver github.com/jackc/pgx/v5/stdlib, not %T", raw)
		}
		config = c.Conn().Config()
		config.OnNotification = nil // pgx sets it to the buffer of the old connection
		return nil
	})
	return config, err
}
