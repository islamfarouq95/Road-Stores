package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func decodeBackup(raw string) (Store, error) {
	var saved Store
	dec := json.NewDecoder(strings.NewReader(strings.TrimPrefix(raw, "\ufeff")))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&saved); err != nil {
		return saved, fmt.Errorf("ملف النسخة الاحتياطية غير صالح")
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return saved, fmt.Errorf("ملف النسخة الاحتياطية غير صالح")
	}
	if !strings.Contains(raw, "\"Warehouses\"") || !strings.Contains(raw, "\"Items\"") || !strings.Contains(raw, "\"Documents\"") {
		return saved, fmt.Errorf("ملف النسخة الاحتياطية ناقص")
	}
	_, _, err := saved.ledger()
	return saved, err
}

func (a *App) restore(raw string) error {
	saved, err := decodeBackup(raw)
	if err != nil {
		return err
	}
	before, err := json.Marshal(a.store)
	if err != nil {
		return err
	}
	name := "before-restore-" + time.Now().Format("20060102-150405.000000000") + ".json"
	if err = os.WriteFile(filepath.Join(filepath.Dir(a.path), name), before, 0600); err != nil {
		return err
	}
	return a.save(saved)
}
