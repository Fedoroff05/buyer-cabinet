package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	_ "github.com/mattn/go-sqlite3"
)

//go:embed dist/index.html dist/style.css dist/app.js dist/pipes.svg dist/order.json dist/invoice-demo.pdf
var assets embed.FS

type Item struct {
	ID       int     `json:"id"`
	Client   string  `json:"clientName"`
	Supplier *string `json:"supplierName"`
	SKU      *string `json:"supplierSku"`
	Quantity int64   `json:"quantity"`
	Unit     string  `json:"unit"`
	Price    *int64  `json:"unitPriceKopecks"`
	Amount   *int64  `json:"lineTotalKopecks"`
	ETA      *string `json:"shippingEta"`
	Status   string  `json:"status"`
}
type Order struct {
	Number     string          `json:"number"`
	Currency   string          `json:"currency"`
	Payer      json.RawMessage `json:"payer"`
	Invoice    json.RawMessage `json:"invoice"`
	Items      []Item          `json:"items"`
	Count      int             `json:"processedCount"`
	TotalCount int             `json:"totalCount"`
	Total      int64           `json:"totalKopecks"`
	Payment    string          `json:"paymentStatus"`
	Stage      int             `json:"stage"`
	Approved   bool            `json:"approved"`
	Revision   int64           `json:"revision"`
}

func (o *Order) calculate() error {
	o.Total, o.Count, o.TotalCount = 0, 0, len(o.Items)
	for _, p := range o.Items {
		if p.Quantity <= 0 {
			return fmt.Errorf("invalid quantity: %d", p.ID)
		}
		if p.Status == "pending" && p.Price == nil && p.Amount == nil {
			continue
		}
		if p.Status != "matched" || p.Price == nil || p.Amount == nil || p.Supplier == nil || *p.Price <= 0 || *p.Price*p.Quantity != *p.Amount {
			return fmt.Errorf("invalid quote: %d", p.ID)
		}
		o.Total += *p.Amount
		o.Count++
	}
	return nil
}

type service struct{ db *sql.DB }

func openStore(path string) (*service, error) {
	db, err := sql.Open("sqlite3", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	defer func() {
		if err != nil {
			db.Close()
		}
	}()
	raw, _ := assets.ReadFile("dist/order.json")
	var seed Order
	if err = json.Unmarshal(raw, &seed); err != nil {
		return nil, err
	}
	sum, count := seed.Total, seed.Count
	if err = seed.calculate(); err != nil {
		return nil, err
	}
	if seed.Total != sum || seed.Count != count {
		db.Close()
		return nil, errors.New("source totals mismatch")
	}
	_, err = db.Exec(`CREATE TABLE IF NOT EXISTS orders(number TEXT PRIMARY KEY, payload BLOB NOT NULL);
 CREATE TABLE IF NOT EXISTS sessions(id TEXT PRIMARY KEY, stage INTEGER NOT NULL CHECK(stage BETWEEN 0 AND 4), approved INTEGER NOT NULL, revision INTEGER NOT NULL, expires INTEGER NOT NULL);
 CREATE INDEX IF NOT EXISTS expiry ON sessions(expires);`)
	if err != nil {
		return nil, err
	}
	_, err = db.Exec("INSERT OR IGNORE INTO orders VALUES(?,?)", seed.Number, raw)
	if err != nil {
		return nil, err
	}
	return &service{db}, nil
}

const route = "/api/orders/853933"

func (s *service) session(w http.ResponseWriter, r *http.Request) (string, error) {
	if c, e := r.Cookie("cabinet"); e == nil && len(c.Value) == 48 {
		var id string
		err := s.db.QueryRow("SELECT id FROM sessions WHERE id=? AND expires>unixepoch()", c.Value).Scan(&id)
		if err == nil {
			return id, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return "", err
		}
	}
	if r.Method != "GET" || r.URL.Path != route {
		return "", sql.ErrNoRows
	}
	var buf [24]byte
	if _, e := rand.Read(buf[:]); e != nil {
		return "", e
	}
	id := hex.EncodeToString(buf[:])
	s.db.Exec("DELETE FROM sessions WHERE expires<=unixepoch()")
	if _, e := s.db.Exec("INSERT INTO sessions VALUES(?,1,0,1,unixepoch()+86400)", id); e != nil {
		return "", e
	}
	http.SetCookie(w, &http.Cookie{Name: "cabinet", Value: id, Path: "/api/", HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https", MaxAge: 86400})
	return id, nil
}

func (s *service) snapshot(id string) (Order, error) {
	var o Order
	var raw []byte
	var stage int
	var approved bool
	var rev int64
	err := s.db.QueryRow(`SELECT payload,stage,approved,revision FROM orders CROSS JOIN sessions
 WHERE number='853933' AND id=? AND expires>unixepoch()`, id).Scan(&raw, &stage, &approved, &rev)
	if err != nil {
		return o, err
	}
	if err = json.Unmarshal(raw, &o); err != nil {
		return o, err
	}
	o.Stage, o.Approved, o.Revision = stage, approved, rev
	if stage == 0 {
		o.Invoice = nil
		o.Payment = "not_issued"
		for i := range o.Items {
			p := &o.Items[i]
			p.Price, p.Amount, p.Supplier, p.SKU, p.ETA = nil, nil, nil, nil, nil
			p.Status = "pending"
		}
	} else if stage >= 3 {
		o.Payment = "paid"
	}
	return o, o.calculate()
}

type command struct {
	Action   string `json:"action"`
	Stage    *int   `json:"stage"`
	Revision int64  `json:"revision"`
}

func (s *service) change(w http.ResponseWriter, r *http.Request, id string) bool {
	if r.Header.Get("Content-Type") != "application/json" || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		http.Error(w, "JSON required", 415)
		return false
	}
	var c command
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	dec.DisallowUnknownFields()
	if dec.Decode(&c) != nil || dec.Decode(new(any)) != io.EOF || c.Revision < 1 {
		http.Error(w, "invalid command", 400)
		return false
	}
	var result sql.Result
	var err error
	switch {
	case c.Action == "demo" && c.Stage != nil && *c.Stage >= 0 && *c.Stage <= 4:
		result, err = s.db.Exec("UPDATE sessions SET stage=?,approved=?,revision=revision+1 WHERE id=? AND revision=?", *c.Stage, *c.Stage >= 3, id, c.Revision)
	case c.Action == "approve" && c.Stage == nil:
		result, err = s.db.Exec("UPDATE sessions SET approved=1,revision=revision+1 WHERE id=? AND revision=? AND stage=2 AND approved=0", id, c.Revision)
	default:
		http.Error(w, "invalid action", 400)
		return false
	}
	if err != nil {
		http.Error(w, "storage unavailable", 503)
		return false
	}
	if n, _ := result.RowsAffected(); n != 1 {
		http.Error(w, "conflict", 409)
		return false
	}
	return true
}

func (s *service) api(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	id, err := s.session(w, r)
	if errors.Is(err, sql.ErrNoRows) {
		http.Error(w, "session expired", 401)
		return
	}
	if err != nil {
		http.Error(w, "storage unavailable", 503)
		return
	}
	if r.Method == "POST" && !s.change(w, r, id) {
		return
	}
	o, err := s.snapshot(id)
	if err != nil {
		http.Error(w, "order unavailable", 503)
		return
	}
	if r.URL.Path == route+"/invoice" {
		if o.Stage == 0 {
			http.Error(w, "invoice not ready", 409)
			return
		}
		file, _ := assets.ReadFile("dist/invoice-demo.pdf")
		w.Header().Set("Content-Type", "application/pdf")
		w.Header().Set("Content-Disposition", `attachment; filename="invoice-demo.pdf"`)
		w.Write(file)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(o)
}

func (s *service) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+route, s.api)
	mux.HandleFunc("POST "+route, s.api)
	mux.HandleFunc("GET "+route+"/invoice", s.api)
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		if s.db.PingContext(r.Context()) != nil {
			http.Error(w, "unavailable", 503)
			return
		}
		fmt.Fprintln(w, "ok")
	})
	for _, file := range []string{"app.js", "style.css", "pipes.svg"} {
		mux.HandleFunc("GET /"+file, func(w http.ResponseWriter, r *http.Request) { http.ServeFileFS(w, r, assets, "dist/"+file) })
	}
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		page, _ := assets.ReadFile("dist/index.html")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		io.WriteString(w, strings.Replace(string(page), "<html ", `<html data-api="`+route+`" `, 1))
	})
	return mux
}

func main() {
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	path := os.Getenv("DB_PATH")
	if path == "" {
		path = "cabinet.db"
	}
	s, err := openStore(path)
	if err != nil {
		log.Fatal(err)
	}
	defer s.db.Close()
	server := &http.Server{Addr: ":" + port, Handler: s.handler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 60 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		timeout, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		server.Shutdown(timeout)
	}()
	log.Print("Listening on ", server.Addr)
	if err = server.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}
