package database

import (
	"strings"
	"testing"

	"stateproof/internal/workflow"
)

func TestDecodeProjectedStateUsesPrimaryKeyOrder(t *testing.T) {
	table := workflow.Table{Schema: "public", Name: "orders", Columns: []string{"item", "id", "total"}}
	input := "{\"keyColumns\":[\"id\",\"item\"], \"rows\":[{\"total\":9007199254740993,\"id\":12,\"item\":\"a\"}]}\n"
	state, err := decode(strings.NewReader(input), []workflow.Table{table}, nil)
	if err != nil {
		t.Fatal(err)
	}
	row := state["public.orders"].Rows["[12,\"a\"]"]
	if string(row) != "{\"id\":12,\"item\":\"a\",\"total\":9007199254740993}" {
		t.Fatalf("unexpected state: %s", row)
	}
	table.Columns = []string{"item", "total"}
	if _, err := decode(strings.NewReader(input), []workflow.Table{table}, nil); err == nil {
		t.Fatal("missing primary-key projection was accepted")
	}
}
