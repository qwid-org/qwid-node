package handlers

import (
	"path/filepath"
	"reflect"
	"sort"
	"testing"
)

// scanReleased is ReleasedIDs as it was: a scan of every entry.
func scanReleased(x string) []string {
	Users.mu.RLock()
	defer Users.mu.RUnlock()
	var ids []string
	for id, e := range Users.users {
		if e.ReleasedName != "" && (e.ReleasedEmail == x || e.ReleasedName == x) {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool {
		if ti, tj := releasedAt(ids[i]), releasedAt(ids[j]); ti != tj {
			return ti > tj
		}
		return ids[i] > ids[j]
	})
	if len(ids) > maxReleasedPerAddress {
		ids = ids[:maxReleasedPerAddress]
	}
	return ids
}

// (e): every login by address scanned the whole registry for released
// entries. ReleasedIDs reads an index, rebuilt where released entries come
// and go (a load, a release); a release whose save fails leaves both as they
// were. Its answers are the scan's.
func TestReleasedIDsReadAnIndex(t *testing.T) {
	newEmailTestEnv(t)
	mustRegister(t, "vic@example.com", "pw-generation-a")
	releaseByMailbox(t, "vic@example.com")
	mustRegister(t, "vic@example.com", "pw-generation-b")
	check := func(stage string) {
		t.Helper()
		for _, x := range []string{"vic@example.com", "ann@example.com", ""} {
			if got, want := Users.ReleasedIDs(x), scanReleased(x); !reflect.DeepEqual(got, want) {
				t.Fatalf("%s: ReleasedIDs(%q) = %v, the entries give %v", stage, x, got, want)
			}
		}
	}
	check("after a release")
	if len(Users.ReleasedIDs("vic@example.com")) != 1 {
		t.Fatal("the released entry is not found")
	}

	if err := InitUserRegistry(WebsiteBasePath); err != nil {
		t.Fatal(err)
	}
	check("after a reload")

	e := Users.GetEntry("vic@example.com")
	path := Users.filePath
	Users.filePath = filepath.Join(WebsiteBasePath, "missing", "users.json")
	if ok, err := Users.ReleaseUnconfirmed("vic@example.com", e.Email, e.CreatedAt); ok || err == nil {
		t.Fatalf("release with a failing save: %v %v", ok, err)
	}
	Users.filePath = path
	check("after a failed release")

	// The index answers, not a scan: an entry put in without indexing is
	// not seen.
	Users.mu.Lock()
	Users.users["ann@example.com#1700000000"] = &UserEntry{ReleasedName: "ann@example.com", ReleasedEmail: "ann@example.com"}
	Users.mu.Unlock()
	if ids := Users.ReleasedIDs("ann@example.com"); len(ids) != 0 {
		t.Fatalf("ReleasedIDs scanned the entries: %v", ids)
	}
}
