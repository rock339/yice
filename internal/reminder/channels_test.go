package reminder

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"yice/internal/store"
)

func TestSMTPHonorsContextAndDeadline(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	accepted := make(chan struct{})
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		close(accepted)
		// Stall after accepting: never send an SMTP greeting.
		buf := make([]byte, 1)
		_, _ = conn.Read(buf)
	}()
	host, portStr, _ := net.SplitHostPort(ln.Addr().String())
	var port int
	for _, c := range portStr {
		port = port*10 + int(c-'0')
	}
	cfg := &store.SMTPConfig{
		Host: host, Port: port, TLSMode: "none", FromAddress: "from@example.com", Enabled: true,
	}
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, code, err := sendSMTPMail(ctx, cfg, "from@example.com", "", "to@example.com", "subj", "body", "job-1", 1)
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("expected stalled SMTP server to error")
	}
	if elapsed > 2*time.Second {
		t.Fatalf("SMTP send ignored context cancel/deadline: elapsed=%s code=%s err=%v", elapsed, code, err)
	}
}

func TestBarkDoesNotFollowRedirects(t *testing.T) {
	var targetHits atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()
	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/push", http.StatusFound)
	}))
	defer redirector.Close()

	st, u := setup(t)
	dev, err := st.CreateBarkDevice(context.Background(), u.ID, "redirect", redirector.URL, "device-key", true)
	if err != nil {
		t.Fatal(err)
	}
	ch := &BarkChannel{Store: st}
	if _, _, err := ch.Send(context.Background(), dev, "title", "body"); err == nil {
		t.Fatal("expected redirect response to fail instead of being followed")
	}
	if targetHits.Load() != 0 {
		t.Fatalf("Bark followed redirect to SSRF target (%d hits)", targetHits.Load())
	}
}
