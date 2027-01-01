// Command fakedns is the DNS server the browser tests fill with records
// (internal/mailsetup/dnstest), with a small HTTP API to set them. web/e2e/run.sh
// starts it and points the server under test at it with
// TEAMUP_MAIL_DNS_SERVERS. Nothing in production uses it.
//
//	fakedns -dns 127.0.0.1:55476 -api 127.0.0.1:55477
//
// The API:
//
//	POST   /records  {"type": "TXT", "name": "...", "values": ["..."]}
//	                 {"type": "TXT", "name": "...", "parts": ["...", "..."]}   one record of several strings
//	                 {"type": "A", "name": "...", "values": ["192.0.2.10"]}
//	                 {"type": "MX", "name": "...", "values": ["mail.example.test"], "preference": 10}
//	                 {"type": "PTR", "name": "192.0.2.10", "values": ["mail.example.test"]}
//	                 {"type": "CNAME", "name": "...", "values": ["target"]}
//	DELETE /records?name=...   forgets every record of a name
//	POST   /reset              forgets everything
package main

import (
	"encoding/json"
	"flag"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/teamup/teamup/internal/mailsetup/dnstest"
)

type record struct {
	Type       string   `json:"type"`
	Name       string   `json:"name"`
	Values     []string `json:"values"`
	Parts      []string `json:"parts"`
	Preference uint16   `json:"preference"`
}

func main() {
	dnsAddr := flag.String("dns", "127.0.0.1:5353", "where to answer DNS (UDP and TCP)")
	apiAddr := flag.String("api", "127.0.0.1:5354", "where to take records over HTTP")
	flag.Parse()

	srv, err := dnstest.Listen(*dnsAddr)
	if err != nil {
		log.Fatalf("fakedns: listen for DNS on %s: %v", *dnsAddr, err)
	}
	defer srv.Close()

	mux := http.NewServeMux()
	mux.HandleFunc("/records", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPost:
			var rec record
			if err := json.NewDecoder(r.Body).Decode(&rec); err != nil || rec.Name == "" {
				http.Error(w, "a record needs a type, a name and values", http.StatusBadRequest)
				return
			}
			switch strings.ToUpper(rec.Type) {
			case "TXT":
				if len(rec.Parts) > 0 {
					srv.SetTXTSplit(rec.Name, rec.Parts...)
				} else {
					srv.SetTXT(rec.Name, rec.Values...)
				}
			case "A":
				srv.SetA(rec.Name, rec.Values...)
			case "MX":
				for _, v := range rec.Values {
					srv.SetMX(rec.Name, v, rec.Preference)
				}
			case "PTR":
				for _, v := range rec.Values {
					srv.SetPTR(rec.Name, v)
				}
			case "CNAME":
				for _, v := range rec.Values {
					srv.SetCNAME(rec.Name, v)
				}
			default:
				http.Error(w, "type is TXT, A, MX, PTR or CNAME", http.StatusBadRequest)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		case http.MethodDelete:
			srv.Remove(r.URL.Query().Get("name"))
			w.WriteHeader(http.StatusNoContent)
		default:
			http.Error(w, "POST or DELETE", http.StatusMethodNotAllowed)
		}
	})
	mux.HandleFunc("/reset", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST", http.StatusMethodNotAllowed)
			return
		}
		srv.Reset()
		w.WriteHeader(http.StatusNoContent)
	})
	log.Printf("fakedns: DNS on %s, API on %s", srv.Addr(), *apiAddr)
	api := &http.Server{Addr: *apiAddr, Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	log.Fatal(api.ListenAndServe())
}
