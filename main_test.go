package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuyer(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	start := func() *service {
		s, e := openStore(path)
		if e != nil {
			t.Fatal(e)
		}
		return s
	}
	s := start()
	defer func() { s.db.Close() }()
	var cookie *http.Cookie
	call := func(url, body string, status int) Order {
		method := "GET"
		if body != "" {
			method = "POST"
		}
		r := httptest.NewRequest(method, url, strings.NewReader(body))
		if cookie != nil {
			r.AddCookie(cookie)
		}
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.handler().ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s: %d want %d %s", url, body, w.Code, status, w.Body.String())
		}
		if cs := w.Result().Cookies(); len(cs) > 0 {
			cookie = cs[0]
		}
		var o Order
		if url == route && status == 200 {
			if err := json.Unmarshal(w.Body.Bytes(), &o); err != nil {
				t.Fatal(err)
			}
		}
		if url == route+"/invoice" && status == 200 && !strings.HasPrefix(w.Body.String(), "%PDF-") {
			t.Fatal("not PDF")
		}
		if url == "/" && !strings.Contains(w.Body.String(), "data-api=") {
			t.Fatal("API missing")
		}
		return o
	}
	call("/", "", 200)
	call("/app.js", "", 200)
	call("/health", "", 200)
	call("/order.json", "", 404)
	call("/invoice-demo.pdf", "", 404)
	call(route+"/invoice", "", 401)
	o := call(route, "", 200)
	if o.Total != 13178600 || o.Count != 9 || len(o.Items) != 10 || o.Items[9].Price != nil {
		t.Fatal("wrong total")
	}
	call(route+"/invoice", "", 200)
	call(route, `{"action":"approve","revision":1}`, 409)
	call(route, `{"action":"demo","stage":6,"revision":1}`, 400)
	call(route, `{"action":"demo","stage":2,"revision":1,"total":0}`, 400)
	call(route, `{"action":"demo","stage":2,"revision":1}`, 200)
	call(route, `{"action":"approve","revision":1}`, 409)
	o = call(route, `{"action":"approve","revision":2}`, 200)
	if !o.Approved || o.Payment != "unpaid" {
		t.Fatal("approval must not pay")
	}
	s.db.Close()
	s = start()
	if !call(route, "", 200).Approved {
		t.Fatal("approval lost")
	}
	first := cookie
	cookie = nil
	if call(route, "", 200).Stage != 1 {
		t.Fatal("sessions mixed")
	}
	cookie = first
	o = call(route, `{"action":"demo","stage":0,"revision":3}`, 200)
	if o.Total != 0 || o.Items[0].Price != nil || string(o.Invoice) != "null" {
		t.Fatal("premature invoice")
	}
	call(route+"/invoice", "", 409)
	o = call(route, `{"action":"demo","stage":3,"revision":4}`, 200)
	if o.Payment != "paid" {
		t.Fatal("assembly requires payment")
	}
	call(route, `{"action":"demo","stage":4,"revision":5}`, 200)
}
