package database

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"stateproof/internal/workflow"
)

const maxRows = 10_000

type State map[string]TableState

type TableState struct {
	KeyColumns []string
	Rows       map[string]json.RawMessage
}

type sqlRunner interface {
	SQL(context.Context, io.Reader, io.Writer, string) error
}

type tableResult struct {
	KeyColumns []string          `json:"keyColumns"`
	Rows       []json.RawMessage `json:"rows"`
}

func Read(ctx context.Context, lane sqlRunner, tables []workflow.Table, redactFields []string) (State, error) {
	var sql strings.Builder
	sql.WriteString("BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY;\nSET LOCAL TIME ZONE 'UTC';\n")
	for _, table := range tables {
		addQuery(&sql, table)
	}
	sql.WriteString("COMMIT;\n")
	var output cappedOutput
	if err := lane.SQL(ctx, strings.NewReader(sql.String()), &output, "read configured PostgreSQL state"); err != nil {
		return nil, err
	}
	return decode(bytes.NewReader(output.data), tables, redactFields)
}

func addQuery(sql *strings.Builder, table workflow.Table) {
	relation := quote(table.Schema) + "." + quote(table.Name)
	fields := make([]string, len(table.Columns))
	for i, column := range table.Columns {
		fields[i] = quote(column)
	}
	fmt.Fprintf(sql, "SELECT json_build_object('keyColumns', COALESCE(("+
		"SELECT json_agg(attribute.attname ORDER BY key.ordinality) "+
		"FROM pg_catalog.pg_constraint AS constraint_def "+
		"CROSS JOIN LATERAL unnest(constraint_def.conkey) WITH ORDINALITY AS key(attnum, ordinality) "+
		"JOIN pg_catalog.pg_attribute AS attribute ON attribute.attrelid = constraint_def.conrelid "+
		"AND attribute.attnum = key.attnum "+
		"WHERE constraint_def.contype = 'p' AND constraint_def.conrelid = '%s'::regclass"+
		"), '[]'::json), 'rows', COALESCE(("+
		"SELECT json_agg(to_jsonb(projected)) FROM (SELECT %s FROM %s LIMIT %d) AS projected"+
		"), '[]'::json));\n", relation, strings.Join(fields, ", "), relation, maxRows+1)
}

func quote(identifier string) string {
	return "\"" + strings.ReplaceAll(identifier, "\"", "\"\"") + "\""
}

func decode(source io.Reader, tables []workflow.Table, redactFields []string) (State, error) {
	scanner := bufio.NewScanner(source)
	scanner.Buffer(make([]byte, 4096), workflow.MaxFileBytes)
	state := make(State, len(tables))
	for _, table := range tables {
		name := table.NameParts()
		if !scanner.Scan() {
			return nil, fmt.Errorf("missing PostgreSQL observation for %s", name)
		}
		var result tableResult
		if err := json.Unmarshal(scanner.Bytes(), &result); err != nil {
			return nil, fmt.Errorf("invalid PostgreSQL observation for %s", name)
		}
		if err := validateKeys(table, result.KeyColumns, redactFields); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		if len(result.Rows) > maxRows {
			return nil, fmt.Errorf("%s exceeds %d rows", name, maxRows)
		}
		rows, err := indexRows(result, redactFields)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		state[name] = TableState{KeyColumns: result.KeyColumns, Rows: rows}
	}
	if scanner.Scan() || scanner.Err() != nil {
		return nil, errors.New("invalid trailing PostgreSQL observations")
	}
	return state, nil
}

func validateKeys(table workflow.Table, keys, redactFields []string) error {
	if len(keys) == 0 {
		return errors.New("table needs a primary key")
	}
	for _, key := range keys {
		if workflow.Sensitive(key, redactFields) || !slices.Contains(table.Columns, key) {
			return errors.New("configure every primary-key column and omit sensitive fields")
		}
	}
	return nil
}

func indexRows(result tableResult, redactFields []string) (map[string]json.RawMessage, error) {
	rows := make(map[string]json.RawMessage, len(result.Rows))
	for _, input := range result.Rows {
		row, err := workflow.PrepareJSON(input, redactFields, false)
		if err != nil {
			return nil, err
		}
		var columns map[string]json.RawMessage
		if err := json.Unmarshal(row, &columns); err != nil {
			return nil, errors.New("could not decode database row")
		}
		parts := make([]json.RawMessage, len(result.KeyColumns))
		for i, column := range result.KeyColumns {
			parts[i] = columns[column]
			if len(parts[i]) == 0 || bytes.Equal(parts[i], []byte("null")) {
				return nil, errors.New("database observation has an empty primary-key value")
			}
		}
		key, err := json.Marshal(parts)
		if err != nil {
			return nil, errors.New("could not encode database key")
		}
		if _, exists := rows[string(key)]; exists {
			return nil, errors.New("duplicate primary key in database observation")
		}
		rows[string(key)] = row
	}
	return rows, nil
}

type cappedOutput struct {
	data []byte
}

func (output *cappedOutput) Write(data []byte) (int, error) {
	if len(output.data)+len(data) >= workflow.MaxFileBytes {
		return 0, errors.New("database observation exceeds 16 MiB")
	}
	output.data = append(output.data, data...)
	return len(data), nil
}
