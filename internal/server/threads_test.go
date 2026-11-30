package server

import (
	"net/url"
	"strings"
	"testing"
)

// A job's page asks for its conversation after it has loaded; a message written
// there is on the fragment afterwards, in the language of the reader, and a
// technician reads it too.
func TestAJobsConversationIsWrittenAndReadAsAFragment(t *testing.T) {
	ts, _ := testServer(t)
	advisor := signIn(t, ts, advisorEmail)
	tech := signIn(t, ts, techEmail)

	page := get(t, advisor, ts.URL+"/jobs/"+jobA, 200)
	if !strings.Contains(page, `hx-get="/jobs/`+jobA+`/thread"`) {
		t.Fatalf("the job page does not ask for its conversation")
	}
	if st := postForm(t, ts, advisor, "/jobs/"+jobA+"/thread", url.Values{"body": {"Kunden ringer före lunch"}}); st != 200 {
		t.Fatalf("writing: %d", st)
	}
	if st := postForm(t, ts, advisor, "/jobs/"+jobA+"/thread", url.Values{"body": {"   "}}); st != 400 {
		t.Errorf("an empty message: %d", st)
	}
	if body := get(t, tech, ts.URL+"/jobs/"+jobA+"/thread", 200); !strings.Contains(body, "Kunden ringer före lunch") {
		t.Errorf("the technician does not read it: %s", body)
	}
}
