package tui

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func redirectRequest(t *testing.T, raw string) *http.Request {
	t.Helper()

	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse %q: %v", raw, err)
	}

	return &http.Request{URL: u}
}

func redirectVia(t *testing.T, count int) []*http.Request {
	t.Helper()

	req := redirectRequest(t, "https://dalbang.example.com/v1/bots/bot-1/events")
	via := make([]*http.Request, count)
	for i := range via {
		via[i] = req
	}

	return via
}

func TestSocketRedirectPolicyRejectsCleartextRemoteAndAllowsOnlyLoopbackCleartext(t *testing.T) {
	client, err := NewClient("https://dalbang.example.com", nil)
	if err != nil {
		t.Fatal(err)
	}

	dialClient := client.httpClientForDial()
	tests := []struct {
		prior   string
		target  string
		wantErr bool
	}{
		{"https://dalbang.example.com/v1/bots/bot-1/events", "http://dalbang.example.com/v1/bots/bot-1/events", true},
		{"wss://dalbang.example.com/v1/bots/bot-1/events", "ws://dalbang.example.com/v1/bots/bot-1/events", true},
		{"https://dalbang.example.com/v1/bots/bot-1/events", "http://198.51.100.10/v1/bots/bot-1/events", true},
		{"http://127.0.0.1:8080/v1/bots/bot-1/events", "http://dalbang.example.com/v1/bots/bot-1/events", true},
		{"https://dalbang.example.com/v1/bots/bot-1/events", "ftp://dalbang.example.com/v1/bots/bot-1/events", true},
		{"https://dalbang.example.com/v1/bots/bot-1/events", "http://127.0.0.1:8080/v1/bots/bot-1/events", false},
		{"https://dalbang.example.com/v1/bots/bot-1/events", "http://localhost:8080/v1/bots/bot-1/events", false},
		{"https://dalbang.example.com/v1/bots/bot-1/events", "http://[::1]:8080/v1/bots/bot-1/events", false},
		{"wss://dalbang.example.com/v1/bots/bot-1/events", "ws://127.0.0.1:8080/v1/bots/bot-1/events", false},
		{"https://dalbang.example.com/v1/bots/bot-1/events", "https://other.example.com/v1/bots/bot-1/events", false},
		{"http://127.0.0.1:8080/v1/bots/bot-1/events", "https://dalbang.example.com/v1/bots/bot-1/events", false},
	}

	for _, tc := range tests {
		err := dialClient.CheckRedirect(
			redirectRequest(t, tc.target),
			[]*http.Request{redirectRequest(t, tc.prior)},
		)
		if tc.wantErr && err == nil {
			t.Errorf("redirect %s -> %s: got allowance, want rejection", tc.prior, tc.target)
		}
		if !tc.wantErr && err != nil {
			t.Errorf("redirect %s -> %s: got %v, want allowance", tc.prior, tc.target, err)
		}
	}
}

func TestSocketDialClientPreservesCallerRedirectPolicyWithoutMutatingCaller(t *testing.T) {
	sentinel := errors.New("caller redirect policy")
	caller := &http.Client{CheckRedirect: func(_ *http.Request, via []*http.Request) error {
		if len(via) >= 2 {
			return sentinel
		}

		return nil
	}}

	client, err := NewClient("https://dalbang.example.com", caller)
	if err != nil {
		t.Fatal(err)
	}

	dialClient := client.httpClientForDial()
	if dialClient == caller {
		t.Fatal("dial client aliases the caller-owned client")
	}

	secure := "https://dalbang.example.com/v1/bots/bot-1/events"
	cleartextRemote := "http://dalbang.example.com/v1/bots/bot-1/events"

	if err := dialClient.CheckRedirect(redirectRequest(t, secure), redirectVia(t, 2)); !errors.Is(err, sentinel) {
		t.Errorf("stricter caller policy at two redirects: got %v, want sentinel", err)
	}
	if err := dialClient.CheckRedirect(redirectRequest(t, secure), redirectVia(t, 1)); err != nil {
		t.Errorf("caller-allowed secure redirect: got %v, want allowance", err)
	}
	if err := dialClient.CheckRedirect(redirectRequest(t, cleartextRemote), redirectVia(t, 1)); err == nil || errors.Is(err, sentinel) {
		t.Errorf("caller-allowed cleartext remote redirect: got %v, want policy rejection", err)
	}
	if err := caller.CheckRedirect(redirectRequest(t, cleartextRemote), redirectVia(t, 1)); err != nil {
		t.Errorf("caller client after dial client construction: got %v, want unchanged caller policy", err)
	}
	if dialClient.Timeout != caller.Timeout {
		t.Errorf("dial client timeout = %v, want caller timeout %v", dialClient.Timeout, caller.Timeout)
	}
}

func TestSocketDialClientPreservesCallerUseLastResponse(t *testing.T) {
	caller := &http.Client{CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
		return http.ErrUseLastResponse
	}}

	client, err := NewClient("https://dalbang.example.com", caller)
	if err != nil {
		t.Fatal(err)
	}

	dialClient := client.httpClientForDial()
	secure := "https://dalbang.example.com/v1/bots/bot-1/events"
	if err := dialClient.CheckRedirect(redirectRequest(t, secure), redirectVia(t, 1)); !errors.Is(err, http.ErrUseLastResponse) {
		t.Errorf("caller ErrUseLastResponse: got %v, want http.ErrUseLastResponse", err)
	}
}

func TestSocketDialClientPreservesDefaultRedirectLimit(t *testing.T) {
	client, err := NewClient("https://dalbang.example.com", nil)
	if err != nil {
		t.Fatal(err)
	}

	dialClient := client.httpClientForDial()
	secure := "https://dalbang.example.com/v1/bots/bot-1/events"

	if err := dialClient.CheckRedirect(redirectRequest(t, secure), redirectVia(t, 9)); err != nil {
		t.Errorf("nine prior requests: got %v, want allowance", err)
	}

	err = dialClient.CheckRedirect(redirectRequest(t, secure), redirectVia(t, 10))
	if err == nil || !strings.Contains(err.Error(), "stopped after 10 redirects") {
		t.Errorf("ten prior requests: got %v, want default redirect limit rejection", err)
	}
}
