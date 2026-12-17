package main

import (
	"testing"

	upstream "alloy/internal/http"
	"alloy/internal/serverdefinition"
)

func TestAuthorRequestCollectionsReplaceAndClear(t *testing.T) {
	previous := serverdefinition.Resource{Request: &upstream.RequestPolicy{SetHeaders: map[string]string{"X-Old": "old"}, StripHeaders: []string{"X-Old"}, StripQuery: []string{"old"}}, Verify: &upstream.Verification{Path: "old", Method: "HEAD"}}

	op, err := parseAuthorArgs("http", []string{"update", "api", "--set-header", "X-New=new", "--set-header", "X-Other=other", "--strip-header", "X-New", "--strip-query", "key", "--verify-path", "models"})
	if err != nil {
		t.Fatal(err)
	}

	_, next, err := op.resource(previous)
	if err != nil || len(next.Request.SetHeaders) != 2 || next.Request.SetHeaders["X-New"] != "new" || next.Request.StripHeaders[0] != "X-New" || next.Request.StripQuery[0] != "key" || next.Verify.Path != "models" || next.Verify.Method != "HEAD" {
		t.Fatal(next, err)
	}

	if previous.Request.SetHeaders["X-Old"] != "old" || previous.Verify.Path != "old" {
		t.Fatal("authoring mutated baseline")
	}

	op, err = parseAuthorArgs("http", []string{"update", "api", "--clear-set-headers", "--clear-strip-headers", "--clear-strip-query", "--clear-verify"})
	if err != nil {
		t.Fatal(err)
	}

	_, cleared, err := op.resource(next)
	if err != nil || len(cleared.Request.SetHeaders)+len(cleared.Request.StripHeaders)+len(cleared.Request.StripQuery) != 0 || cleared.Verify != nil {
		t.Fatal(cleared, err)
	}

	for _, args := range [][]string{{"--clear-verify", "--verify-method", "GET"}, {"--clear-set-headers", "--set-header", "X-Feature=on"}, {"--clear-strip-query", "--strip-query", "key"}} {
		if _, err := parseAuthorArgs("http", append([]string{"update", "api"}, args...)); err == nil {
			t.Fatal("accepted conflicting clear/replacement", args)
		}
	}
}
