package main

import (
	"strings"
	"testing"
)

func TestOpeningImport(t *testing.T) {
	initial := Store{Warehouses: []Warehouse{{Code: "WH", Name: "الرئيسي"}}}
	raw := "\ufeff" + strings.Join(openingHeaders, ",") + "\nWH,0007,أسمنت,طن,خامة,١٢٫٥,24\n,,,,,,\n"
	imported, count, err := openingImport(initial, raw, "2026-11-25", "O-01")
	if err != nil || count != 1 {
		t.Fatalf("import: count %d, error %v", count, err)
	}
	balances, _, err := imported.ledger()
	if err != nil || balances[Key{"WH", "0007"}] != (Balance{12500, 300000}) {
		t.Fatalf("balance: %v, error %v", balances, err)
	}
	if _, _, err = openingImport(imported, raw, "2026-11-25", "O-02"); err == nil {
		t.Fatal("second opening balance accepted")
	}
	if _, _, err = openingImport(initial, raw+"WH,0008,حديد,طن,خامة,2,\n", "2026-11-25", "O-01"); err == nil {
		t.Fatal("missing price accepted")
	}
	if len(initial.Items) != 0 || len(initial.Documents) != 0 {
		t.Fatal("source state changed")
	}
}
