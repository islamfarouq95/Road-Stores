package main

import (
	"encoding/json"
	"html/template"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInventoryWorkflow(t *testing.T) {
	a := App{path: filepath.Join(t.TempDir(), "stock.json"), token: "test", view: template.Must(template.New("index").Funcs(template.FuncMap{"amount": amount}).Parse(page))}
	post := func(values url.Values, want string) {
		t.Helper()
		values.Set("token", a.token)
		request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(values.Encode()))
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		reply := httptest.NewRecorder()
		a.serve(reply, request)
		if want == "" && reply.Code != 303 {
			t.Fatalf("expected redirect, got %d: %s", reply.Code, reply.Body.String())
		}
		if want != "" && (reply.Code != 200 || !strings.Contains(reply.Body.String(), want)) {
			t.Fatalf("expected error %q, got %d", want, reply.Code)
		}
	}
	post(url.Values{"action": {"warehouse"}, "code": {"M"}, "name": {"رئيسي"}}, "")
	post(url.Values{"action": {"warehouse"}, "code": {"A"}, "name": {"فرعي ١"}, "parent": {"M"}}, "")
	post(url.Values{"action": {"warehouse"}, "code": {"B"}, "name": {"فرعي ٢"}, "parent": {"M"}}, "")
	post(url.Values{"action": {"item"}, "code": {"001"}, "name": {"زلط"}, "unit": {"طن"}, "kind": {"خامة"}}, "")
	doc := func(kind, no, wh, to, qty, price string) url.Values {
		return url.Values{"action": {"document"}, "number": {no}, "kind": {kind}, "from": {wh}, "to": {to}, "date": {"2026-11-25"}, "item": {"001"}, "qty": {qty}, "price": {price}, "party": {"المقاول"}, "order": {"PO-7"}}
	}
	post(doc("إضافة", "001", "M", "", "100", "20"), "")
	post(doc("إضافة", "002", "M", "", "50", "26"), "")
	post(doc("تحويل", "001", "M", "A", "40", ""), "")
	post(doc("صرف", "001", "A", "", "15", ""), "")
	post(doc("صرف", "002", "A", "", "٢٥٫٠٠١", ""), "المتاح 25")
	post(doc("صرف", "001", "A", "", "10", ""), "رقم الإذن مستخدم")
	post(doc("تحويل", "002", "A", "A", "10", ""), "مخزن وجهة مختلف")
	invalid := doc("صرف", "003", "A", "", "10", "")
	invalid.Add("item", "001")
	invalid.Add("qty", "20")
	invalid.Add("price", "")
	post(invalid, "المتاح 15")
	verify := func(s Store) {
		t.Helper()
		balances, entries, err := s.ledger()
		if err != nil {
			t.Fatal(err)
		}
		if balances[Key{"M", "001"}] != (Balance{110000, 2420000}) || balances[Key{"A", "001"}] != (Balance{25000, 550000}) || balances[Key{"B", "001"}] != (Balance{}) || len(entries) != 5 {
			t.Fatalf("unexpected balances: %+v", balances)
		}
	}
	verify(a.store)
	disk, err := os.ReadFile(a.path)
	if err != nil {
		t.Fatal(err)
	}
	var saved Store
	if err = json.Unmarshal(disk, &saved); err != nil {
		t.Fatal(err)
	}
	verify(saved)
	backup := httptest.NewRecorder()
	a.serve(backup, httptest.NewRequest("GET", "/backup", nil))
	post(doc("صرف", "003", "A", "", "1", ""), "")
	post(url.Values{"action": {"restore"}, "backup": {backup.Body.String()}}, "")
	verify(a.store)
	export := httptest.NewRecorder()
	a.serve(export, httptest.NewRequest("GET", "/?export=1&warehouse=A", nil))
	if !strings.Contains(export.Body.String(), "زلط") || strings.Contains(export.Body.String(), "PO-7,M") {
		t.Fatal("invalid export")
	}
}
