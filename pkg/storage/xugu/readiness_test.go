package xugu

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"strings"
	"testing"
)

func TestReadinessChecksPrefixedSchema(t *testing.T) {
	tables := []string{"OPENFGA_TUPLE", "OPENFGA_CHANGELOG", "OPENFGA_STORE", "OPENFGA_ASSERTION", "OPENFGA_AUTHORIZATION_MODEL"}
	missingErr := errors.New("table or column not found")
	for _, missing := range append([]string{""}, tables...) {
		t.Run("missing_"+missing, func(t *testing.T) {
			seen := map[string]bool{}
			d := &readDB{query: func(_ context.Context, q string, _ []driver.NamedValue) (driver.Rows, error) {
				if strings.HasSuffix(q, " FROM OPENFGA_XUGU_VERSION") {
					return &scriptedRows{columns: []string{"count", "min"}, values: [][]driver.Value{{int64(1), int64(5)}}}, nil
				}
				for _, table := range tables {
					if strings.HasSuffix(q, " FROM "+table+" WHERE 1=0") && !strings.Contains(q, "*") {
						seen[table] = true
						if table == missing {
							return nil, missingErr
						}
						return &scriptedRows{columns: []string{"unused"}}, nil
					}
				}
				t.Fatalf("unexpected readiness query: %s", q)
				return nil, nil
			}}
			db := sql.OpenDB(d)
			defer db.Close()
			s := &Datastore{db: db}
			status, err := s.IsReady(context.Background())
			if missing == "" {
				if err != nil || !status.IsReady || len(seen) != len(tables) {
					t.Fatalf("ready=%v, err=%v, probed=%v", status.IsReady, err, seen)
				}
			} else if status.IsReady || !errors.Is(err, missingErr) {
				t.Fatalf("missing %s: ready=%v, err=%v", missing, status.IsReady, err)
			}
		})
	}
}
