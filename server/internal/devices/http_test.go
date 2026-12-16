package devices

import (
	"fmt"
	"testing"
)

func TestPathsAndPolicies(t *testing.T) {
	for _, p := range []string{"", "Backups", "Backups/Laptop", "a b/file.txt"} {
		if !validPath(p, true) {
			t.Errorf("valid path rejected: %q", p)
		}
	}
	for _, p := range []string{"/etc/passwd", "a/../b", "a//b", "a/", "a\\b", "a\x00b", " a", "a/./b"} {
		if validPath(p, false) {
			t.Errorf("unsafe path accepted: %q", p)
		}
	}
	if validPath("", false) {
		t.Fatal("empty file path accepted")
	}
	for _, tc := range []struct {
		p    []string
		key  string
		want bool
	}{
		{nil, "anything", true}, {[]string{}, "anything", false}, {[]string{""}, "file", true},
		{[]string{"Backups"}, "Backups/file", true}, {[]string{"Backups"}, "Backups2/file", false},
		{[]string{"Backups"}, "Backups", false}, {[]string{"Backups/Laptop"}, "Backups/Other/file", false},
	} {
		if got := allowed(tc.p, tc.key); got != tc.want {
			t.Errorf("allowed(%v,%q) = %v", tc.p, tc.key, got)
		}
	}
}

func TestDeviceScopeIntersection(t *testing.T) {
	if _, ok := bucketScope([]Scope{}, "a"); ok {
		t.Fatal("empty scope allowed bucket")
	}
	if _, ok := bucketScope(nil, "a"); !ok {
		t.Fatal("unrestricted scope denied bucket")
	}
	if _, ok := bucketScope([]Scope{{BucketID: "b"}}, "a"); ok {
		t.Fatal("scope allowed other bucket")
	}
	for _, tc := range []struct {
		a, b []string
		want string
	}{
		{nil, []string{"A"}, "[A]"},
		{[]string{"A"}, []string{"A/B", "C"}, "[A/B]"},
		{[]string{"A/B"}, []string{"A"}, "[A/B]"},
		{[]string{"A"}, []string{"AB"}, "[]"},
	} {
		if got := fmt.Sprint(intersect(tc.a, tc.b)); got != tc.want {
			t.Errorf("intersection = %s, want %s", got, tc.want)
		}
	}
}
