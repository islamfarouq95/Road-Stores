package main

import (
	"encoding/csv"
	"fmt"
	"io"
	"strings"
)

var openingHeaders = []string{"كود المخزن", "كود الخامة", "وصف الخامة", "الوحدة", "التصنيف", "الكمية", "سعر الوحدة"}

func openingImport(s Store, raw, date, ref string) (Store, int, error) {
	if date == "" || ref == "" {
		return s, 0, fmt.Errorf("أدخل تاريخ ورقم إذن الافتتاح")
	}
	r := csv.NewReader(strings.NewReader(strings.TrimPrefix(raw, "\ufeff")))
	r.FieldsPerRecord = -1
	header, err := r.Read()
	if err != nil || len(header) != len(openingHeaders) {
		return s, 0, fmt.Errorf("استخدم قالب الأرصدة الافتتاحية")
	}
	for n, column := range openingHeaders {
		if strings.TrimSpace(header[n]) != column {
			return s, 0, fmt.Errorf("عمود %d لازم يكون %s", n+1, column)
		}
	}
	known := map[string]Item{}
	for _, it := range s.Items {
		known[it.Code] = it
	}
	warehouses := map[string]bool{}
	for _, wh := range s.Warehouses {
		warehouses[wh.Code] = true
	}
	groups := map[string]int{}
	seen := map[Key]bool{}
	var docs []Document
	var items []Item
	count := 0
	for {
		row, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return s, 0, fmt.Errorf("تعذر قراءة CSV: %w", err)
		}
		line, _ := r.FieldPos(0)
		for n := range row {
			row[n] = strings.TrimSpace(row[n])
		}
		if strings.Join(row, "") == "" {
			continue
		}
		bad := func(reason string) (Store, int, error) { return s, 0, fmt.Errorf("الصف %d: %s", line, reason) }
		if len(row) != len(openingHeaders) {
			return bad("عدد الأعمدة غير مطابق للقالب")
		}
		wh, code, name, unit, kind := row[0], row[1], row[2], row[3], row[4]
		if !warehouses[wh] {
			return bad("عرّف المخزن بالكود الصحيح الأول")
		}
		if code == "" || name == "" || unit == "" || (kind != "خامة" && kind != "أصل") {
			return bad("راجع الكود والوصف والوحدة والتصنيف")
		}
		key := Key{wh, code}
		if seen[key] {
			return bad("الصنف مكرر داخل المخزن")
		}
		seen[key] = true
		qty, e := number(row[5])
		if e != nil || qty == 0 {
			return bad("الكمية لازم تكون أكبر من صفر")
		}
		price, e := number(row[6])
		if e != nil {
			return bad("سعر الوحدة مطلوب")
		}
		it, exists := known[code]
		if exists && (it.Name != name || it.Unit != unit || it.Kind != kind) {
			return bad("بيانات الصنف مختلفة عن التعريف الموجود")
		}
		if !exists {
			it = Item{Code: code, Name: name, Unit: unit, Kind: kind}
			known[code] = it
			items = append(items, it)
		}
		pos, exists := groups[wh]
		if !exists {
			pos = len(docs)
			groups[wh] = pos
			docs = append(docs, Document{Number: ref, Date: date, Kind: "رصيد افتتاحي", From: wh})
		}
		docs[pos].Lines = append(docs[pos].Lines, Line{code, qty, price})
		count++
	}
	if count == 0 {
		return s, 0, fmt.Errorf("الملف مفيهوش أرصدة")
	}
	s.Items = append(s.Items, items...)
	s.Documents = append(s.Documents, docs...)
	if _, _, err = s.ledger(); err != nil {
		return s, 0, err
	}
	return s, count, nil
}
