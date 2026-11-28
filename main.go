package main

import (
	"crypto/rand"
	_ "embed"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html/template"
	"log"
	"math/big"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

//go:embed index.html
var page string

type Warehouse struct{ Code, Name, Parent string }
type Item struct {
	Code, Name, Unit, Kind string
	Minimum                int64
}
type Line struct {
	Item       string
	Qty, Price int64
}
type Document struct {
	Number, Date, Kind, From, To, Order, Party, Project, Note string
	Lines                                                     []Line
}
type Balance struct{ Qty, Value int64 }
type Entry struct {
	Document        Document
	Warehouse, Item string
	Qty, Value      int64
	After           Balance
}
type Store struct {
	Warehouses []Warehouse
	Items      []Item
	Documents  []Document
}
type Key struct{ Warehouse, Item string }

const scale int64 = 1000
const maxInput int64 = 1000000000000

func number(raw string) (int64, error) {
	raw = strings.TrimSpace(raw)
	for i, c := range []rune("٠١٢٣٤٥٦٧٨٩") {
		raw = strings.ReplaceAll(raw, string(c), strconv.Itoa(i))
	}
	raw = strings.ReplaceAll(raw, "٫", ".")
	parts := strings.Split(raw, ".")
	bad := fmt.Errorf("اكتب رقم موجب أو صفر بحد أقصى ٣ منازل عشرية")
	if len(parts) > 2 || len(parts[0]) == 0 {
		return 0, bad
	}
	digits := parts[0]
	if len(parts) == 2 {
		if len(parts[1]) > 3 || len(parts[1]) == 0 {
			return 0, bad
		}
		digits += parts[1] + strings.Repeat("0", 3-len(parts[1]))
	} else {
		digits += "000"
	}
	for _, c := range digits {
		if c < '0' || c > '9' {
			return 0, bad
		}
	}
	n, e := strconv.ParseInt(digits, 10, 64)
	if e != nil || n > maxInput {
		return 0, bad
	}
	return n, nil
}

func amount(n int64) string {
	if n < 0 {
		return "-" + amount(-n)
	}
	return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%d.%03d", n/scale, n%scale), "0"), ".")
}

func muldiv(a, b, d int64) (int64, error) {
	n := new(big.Int).Mul(big.NewInt(a), big.NewInt(b))
	n.Add(n, big.NewInt(d/2))
	n.Quo(n, big.NewInt(d))
	if !n.IsInt64() || n.Int64() > 1<<60 {
		return 0, fmt.Errorf("القيمة أكبر من الحد المسموح")
	}
	return n.Int64(), nil
}

func (s Store) ledger() (map[Key]Balance, []Entry, error) {
	balances := map[Key]Balance{}
	var entries []Entry
	warehouses := map[string]bool{}
	items := map[string]bool{}
	for _, w := range s.Warehouses {
		if w.Code == "" || w.Name == "" || warehouses[w.Code] || (w.Parent != "" && !warehouses[w.Parent]) {
			return nil, nil, fmt.Errorf("تعريف مخزن غير صالح أو مكرر")
		}
		warehouses[w.Code] = true
	}
	for _, i := range s.Items {
		if i.Code == "" || i.Name == "" || i.Unit == "" || items[i.Code] || (i.Kind != "خامة" && i.Kind != "أصل") || i.Minimum < 0 {
			return nil, nil, fmt.Errorf("تعريف صنف غير صالح أو مكرر")
		}
		items[i.Code] = true
	}
	seen := map[[4]string]bool{}
	last := map[Key]string{}
	move := func(d Document, k Key, q, v int64) error {
		if d.Date < last[k] {
			return fmt.Errorf("تاريخ الإذن أقدم من آخر حركة للصنف %s في مخزن %s", k.Item, k.Warehouse)
		}
		b := balances[k]
		b.Qty += q
		b.Value += v
		if b.Qty < 0 || b.Value < 0 || b.Value > 1<<60 || b.Qty > 1<<60 {
			return fmt.Errorf("رصيد غير صالح للصنف %s", k.Item)
		}
		balances[k] = b
		last[k] = d.Date
		entries = append(entries, Entry{d, k.Warehouse, k.Item, q, v, b})
		return nil
	}
	for _, d := range s.Documents {
		if d.Number == "" || len(d.Date) != 10 || !warehouses[d.From] || len(d.Lines) == 0 {
			return nil, nil, fmt.Errorf("بيانات الإذن ناقصة")
		}
		if _, e := time.Parse("2006-01-02", d.Date); e != nil {
			return nil, nil, fmt.Errorf("تاريخ الإذن غير صالح")
		}
		switch d.Kind {
		case "إضافة":
			if d.Order == "" || d.Party == "" {
				return nil, nil, fmt.Errorf("أدخل رقم أمر التوريد والمورد")
			}
		case "صرف":
			if d.Party == "" {
				return nil, nil, fmt.Errorf("أدخل جهة الصرف أو المستلم")
			}
		case "تحويل":
			if !warehouses[d.To] || d.To == d.From {
				return nil, nil, fmt.Errorf("اختار مخزن وجهة مختلف")
			}
		case "رصيد افتتاحي":
		default:
			return nil, nil, fmt.Errorf("نوع الإذن غير معروف")
		}
		ref := [4]string{d.Kind, d.From, d.Date[:4], d.Number}
		if seen[ref] {
			return nil, nil, fmt.Errorf("رقم الإذن مستخدم لنفس النوع والمخزن والسنة")
		}
		seen[ref] = true
		for _, l := range d.Lines {
			if !items[l.Item] || l.Qty <= 0 || l.Qty > maxInput || l.Price < 0 || l.Price > maxInput {
				return nil, nil, fmt.Errorf("راجع كود الصنف والكمية والسعر")
			}
			k := Key{d.From, l.Item}
			var v int64
			var e error
			if d.Kind == "إضافة" || d.Kind == "رصيد افتتاحي" {
				if d.Kind == "رصيد افتتاحي" && last[k] != "" {
					return nil, nil, fmt.Errorf("الصنف %s له حركة سابقة في المخزن", l.Item)
				}
				v, e = muldiv(l.Qty, l.Price, scale)
				if e == nil {
					e = move(d, k, l.Qty, v)
				}
			} else {
				b := balances[k]
				if l.Qty > b.Qty {
					return nil, nil, fmt.Errorf("رصيد %s المتاح %s", l.Item, amount(b.Qty))
				}
				v, e = muldiv(l.Qty, b.Value, b.Qty)
				if e == nil {
					e = move(d, k, -l.Qty, -v)
				}
				if e == nil && d.Kind == "تحويل" {
					e = move(d, Key{d.To, l.Item}, l.Qty, v)
				}
			}
			if e != nil {
				return nil, nil, e
			}
		}
	}
	return balances, entries, nil
}

type App struct {
	mu          sync.Mutex
	path, token string
	store       Store
	view        *template.Template
}

func (a *App) save(s Store) error {
	b, e := json.MarshalIndent(s, "", "  ")
	if e != nil {
		return e
	}
	f, e := os.CreateTemp(filepath.Dir(a.path), "inventory-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	_, e = f.Write(b)
	if e == nil {
		e = f.Sync()
	}
	closeErr := f.Close()
	if e == nil {
		e = closeErr
	}
	if e == nil {
		e = replaceFile(f.Name(), a.path)
	}
	if e == nil {
		a.store = s
	}
	return e
}

type Row struct {
	Warehouse Warehouse
	Item      Item
	Balance   Balance
	Low       bool
}
type View struct {
	Store                                            Store
	Token, Error, Today, Warehouse, Item, Start, End string
	Rows                                             []Row
	Entries                                          []Entry
}

func (a *App) show(w http.ResponseWriter, r *http.Request, message string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	q := r.URL.Query()
	v := View{Store: a.store, Token: a.token, Error: message, Today: time.Now().Format("2006-01-02"), Warehouse: q.Get("warehouse"), Item: q.Get("item"), Start: q.Get("start"), End: q.Get("end")}
	var s Store = a.store
	if v.End != "" {
		s.Documents = nil
		for _, d := range a.store.Documents {
			if d.Date <= v.End {
				s.Documents = append(s.Documents, d)
			}
		}
	}
	balances, entries, _ := s.ledger()
	for _, wh := range s.Warehouses {
		for _, it := range s.Items {
			if (v.Warehouse == "" || v.Warehouse == wh.Code) && (v.Item == "" || v.Item == it.Code) {
				b := balances[Key{wh.Code, it.Code}]
				v.Rows = append(v.Rows, Row{wh, it, b, it.Minimum > 0 && b.Qty < it.Minimum})
			}
		}
	}
	for _, e := range entries {
		if (v.Warehouse == "" || v.Warehouse == e.Warehouse) && (v.Item == "" || v.Item == e.Item) && (v.Start == "" || e.Document.Date >= v.Start) {
			v.Entries = append(v.Entries, e)
		}
	}
	if q.Get("export") == "1" {
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", "attachment; filename=stock-card.csv")
		fmt.Fprint(w, "\ufeff")
		c := csv.NewWriter(w)
		c.Write([]string{"كود الخامة", "وصف الخامة", "التاريخ", "رقم الاذن", "نوع الحركة", "المخزن", "أمر التوريد", "كمية الحركة", "قيمة الحركة", "الرصيد", "قيمة الرصيد"})
		names := map[string]string{}
		for _, it := range s.Items {
			names[it.Code] = it.Name
		}
		for _, e := range v.Entries {
			d := e.Document
			c.Write([]string{csvText(e.Item), csvText(names[e.Item]), d.Date, csvText(d.Number), d.Kind, csvText(e.Warehouse), csvText(d.Order), amount(e.Qty), amount(e.Value), amount(e.After.Qty), amount(e.After.Value)})
		}
		c.Flush()
		return
	}
	if e := a.view.Execute(w, v); e != nil {
		log.Print(e)
	}
}
func csvText(s string) string {
	if strings.HasPrefix(s, "0") || strings.ContainsAny(string([]rune(strings.TrimSpace(s) + " ")[0]), "=+-@") || strings.HasPrefix(s, "\t") || strings.HasPrefix(s, "\r") {
		return "'" + s
	}
	return s
}

func (a *App) change(r *http.Request) error {
	s := a.store
	get := func(key string) string { return strings.TrimSpace(r.FormValue(key)) }
	switch get("action") {
	case "opening":
		imported, _, err := openingImport(s, get("data"), get("date"), get("number"))
		if err != nil {
			return err
		}
		return a.save(imported)
	case "restore":
		return a.restore(get("backup"))
	case "warehouse":
		s.Warehouses = append(s.Warehouses, Warehouse{get("code"), get("name"), get("parent")})
	case "item":
		m := int64(0)
		if get("minimum") != "" {
			var e error
			m, e = number(get("minimum"))
			if e != nil {
				return e
			}
		}
		s.Items = append(s.Items, Item{get("code"), get("name"), get("unit"), get("kind"), m})
	case "document":
		d := Document{Number: get("number"), Date: get("date"), Kind: get("kind"), From: get("from"), To: get("to"), Order: get("order"), Party: get("party"), Project: get("project"), Note: get("note")}
		codes, quantities, prices := r.PostForm["item"], r.PostForm["qty"], r.PostForm["price"]
		if len(codes) != len(quantities) || len(codes) != len(prices) {
			return fmt.Errorf("راجع بنود الإذن")
		}
		for i, code := range codes {
			q, e := number(quantities[i])
			if e != nil {
				return e
			}
			p := int64(0)
			if d.Kind == "إضافة" || d.Kind == "رصيد افتتاحي" {
				p, e = number(prices[i])
				if e != nil {
					return fmt.Errorf("سعر الوحدة مطلوب لكل بند. %w", e)
				}
			}
			d.Lines = append(d.Lines, Line{code, q, p})
		}
		s.Documents = append(s.Documents, d)
	default:
		return fmt.Errorf("عملية غير معروفة")
	}
	if _, _, e := s.ledger(); e != nil {
		return e
	}
	return a.save(s)
}

func (a *App) serve(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	defer a.mu.Unlock()
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if r.Method == "POST" {
		r.Body = http.MaxBytesReader(w, r.Body, 32<<20)
		if r.ParseForm() != nil || r.PostForm.Get("token") != a.token {
			http.Error(w, "طلب غير صالح", http.StatusForbidden)
			return
		}
		if e := a.change(r); e != nil {
			a.show(w, r, e.Error())
			return
		}
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	if r.Method != "GET" {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if r.URL.Path == "/opening-template" {
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", "attachment; filename=opening-balances.csv")
		fmt.Fprint(w, "\ufeff")
		writer := csv.NewWriter(w)
		writer.Write(openingHeaders)
		writer.Flush()
		return
	}
	if r.URL.Path == "/backup" {
		w.Header().Set("Content-Disposition", "attachment; filename=roadstores-backup.json")
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(a.store)
		return
	}
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	a.show(w, r, "")
}

func main() {
	dir, e := os.UserConfigDir()
	if e != nil {
		log.Fatal(e)
	}
	dir = filepath.Join(dir, "RoadStores")
	if e = os.MkdirAll(dir, 0700); e != nil {
		log.Fatal(e)
	}
	lock, e := net.Listen("tcp4", "127.0.0.1:39763")
	if e != nil {
		log.Fatal("اقفل النسخة المفتوحة من البرنامج الأول: ", e)
	}
	defer lock.Close()
	a := App{path: filepath.Join(dir, "stock.json"), view: template.Must(template.New("index").Funcs(template.FuncMap{"amount": amount}).Parse(page))}
	b, e := os.ReadFile(a.path)
	if e == nil {
		if e = json.Unmarshal(b, &a.store); e != nil {
			log.Fatal(e)
		}
	} else if !os.IsNotExist(e) {
		log.Fatal(e)
	}
	if _, _, e = a.store.ledger(); e != nil {
		log.Fatal(e)
	}
	secret := make([]byte, 32)
	if _, e = rand.Read(secret); e != nil {
		log.Fatal(e)
	}
	a.token = hex.EncodeToString(secret)
	url := "http://" + lock.Addr().String() + "/"
	fmt.Println(url)
	fmt.Println("Keep this window open while using RoadStores.")
	if runtime.GOOS == "windows" {
		exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", url).Start()
	}
	server := http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != lock.Addr().String() {
			http.Error(w, "Invalid host", 400)
			return
		}
		a.serve(w, r)
	}), ReadHeaderTimeout: 5 * time.Second}
	log.Fatal(server.Serve(lock))
}
