package server

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// The plates page is usable from nothing: the owner records a licence, sees it
// listed with a way to put a plate under it, adds the plate, and the plate is
// there; a salesperson reads the plates and is offered neither form.
func TestTheOwnerRecordsALicenceAndAddsAPlateFromThePage(t *testing.T) {
	ts, pool := testServer(t)
	dealerShop(t, pool)
	owner := signIn(t, ts, ownerEmail)

	resp := postModuleForm(t, owner, ts.URL, "/dealer/plates/licence", url.Values{"reference": {"HL-2026-1"},
		"from": {"2026-01-01"}, "to": {"2027-12-31"}, "insurer": {"Trygg AB"}, "policy": {"P-99"}})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("recording the licence: %d %s", resp.StatusCode, readBody(t, resp))
	}
	resp, _ = owner.Get(ts.URL + "/dealer/plates")
	page := readBody(t, resp)
	i := strings.Index(page, `name="licence"><option value="`)
	if i < 0 || !strings.Contains(page, "HL-2026-1") {
		t.Fatalf("the page offers no way to put a plate under the licence:\n%s", page)
	}
	licence := page[i+len(`name="licence"><option value="`):][:36]
	resp = postModuleForm(t, owner, ts.URL, "/dealer/plates/plate", url.Values{"licence": {licence}, "plate": {"hl 001"}})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("adding the plate: %d %s", resp.StatusCode, readBody(t, resp))
	}
	resp, _ = owner.Get(ts.URL + "/dealer/plates")
	if page = readBody(t, resp); !strings.Contains(page, "HL001") {
		t.Errorf("the plate is not on the page:\n%s", page)
	}
	sales := signIn(t, ts, salesEmail)
	resp, _ = sales.Get(ts.URL + "/dealer/plates")
	page = readBody(t, resp)
	if resp.StatusCode != http.StatusOK || !strings.Contains(page, "HL001") || strings.Contains(page, `action="/dealer/plates/plate"`) || strings.Contains(page, `action="/dealer/plates/licence"`) {
		t.Errorf("the salesperson's page: %d", resp.StatusCode)
	}

	// A refusal is shown on the page, not only answered with a status.
	resp = postModuleForm(t, owner, ts.URL, "/dealer/plates/out", url.Values{"plate": {licence}, "registration": {"ABC 123"}, "purpose": {"test_drive"}})
	if body := readBody(t, resp); resp.StatusCode != http.StatusBadRequest && resp.StatusCode != http.StatusNotFound || !strings.Contains(body, `role="alert"`) {
		t.Errorf("a refused hand-out: %d, and the page says nothing:\n%s", resp.StatusCode, body)
	}
}
