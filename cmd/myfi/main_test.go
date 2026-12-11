package main

import (
	"bytes"
	"context"
	"testing"
)

func TestRunVersion(t *testing.T) {
	var out, errOut bytes.Buffer
	code := run(context.Background(), []string{"version"}, func(string) string { return "" }, &out, &errOut)
	if code != 0 || out.String() != "dev\n" {
		t.Fatalf("code %d out %q err %q", code, out.String(), errOut.String())
	}
}

func TestRunUnknownArgument(t *testing.T) {
	var out, errOut bytes.Buffer
	code := run(context.Background(), []string{"bogus"}, func(string) string { return "" }, &out, &errOut)
	if code != 2 || errOut.Len() == 0 || out.Len() != 0 {
		t.Fatalf("code %d out %q err %q", code, out.String(), errOut.String())
	}
}
