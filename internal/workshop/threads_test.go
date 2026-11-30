package workshop_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/RedaEkengren/FreeSMS/internal/access"
	"github.com/RedaEkengren/FreeSMS/internal/workshop"
)

// A conversation hangs on a record and is read there; an edit is a new version
// beside the old; a mention reaches the colleague's list, once, until they have
// read it; and each kind of record keeps to its own rule about who may talk.
func TestAConversationHangsOnItsRecordAndMentionsReachTheColleague(t *testing.T) {
	pool := setup(t)
	ctx := context.Background()
	job := newJob(t, pool)
	anna := salesperson(t, pool, "Anna Säljare", "anna.t@example.test")
	me := everything(advisor())

	if _, err := workshop.PostThreadMessage(ctx, pool, me, workshop.ThreadJob, job, "   ", nil); !errors.Is(err, workshop.ErrInvalid) {
		t.Errorf("an empty message: %v", err)
	}
	if _, err := workshop.PostThreadMessage(ctx, pool, me, workshop.ThreadJob, job, strings.Repeat("x", 2001), nil); !errors.Is(err, workshop.ErrInvalid) {
		t.Errorf("a message that is too long: %v", err)
	}
	if _, err := workshop.PostThreadMessage(ctx, pool, me, workshop.ThreadJob, "11111111-1111-1111-1111-111111111111", "Hej", nil); !errors.Is(err, workshop.ErrNotFound) {
		t.Errorf("a record that is not there: %v", err)
	}
	if _, err := workshop.PostThreadMessage(ctx, pool, me, workshop.ThreadJob, job, "Hej", []string{"22222222-2222-2222-2222-222222222222"}); !errors.Is(err, workshop.ErrInvalid) {
		t.Errorf("a mention of nobody who works here: %v", err)
	}
	if got, _ := workshop.ThreadOf(ctx, pool, me, workshop.ThreadJob, job); len(got) != 0 {
		t.Errorf("a refused message was kept: %+v", got)
	}
	// Anna sells cars: she is not in the workshop, so a job is not hers to talk on.
	if _, err := workshop.PostThreadMessage(ctx, pool, anna, workshop.ThreadJob, job, "Hej", nil); !errors.Is(err, access.ErrForbidden) {
		t.Errorf("a salesperson wrote on a job: %v", err)
	}
	first, err := workshop.PostThreadMessage(ctx, pool, me, workshop.ThreadVehicle, vehicleA, "Kunden vill ha bilen före fredag", []string{anna.UserID})
	if err != nil {
		t.Fatalf("writing on the vehicle: %v", err)
	}
	// A technician reads and writes on a vehicle; a booking is not theirs.
	if got, err := workshop.ThreadOf(ctx, pool, technician(), workshop.ThreadVehicle, vehicleA); err != nil || len(got) != 1 {
		t.Errorf("a technician on the vehicle: %+v, %v", got, err)
	}
	if _, err := workshop.ThreadOf(ctx, pool, technician(), workshop.ThreadRentalBooking, vehicleA); !errors.Is(err, access.ErrForbidden) && !errors.Is(err, access.ErrModuleOff) {
		t.Errorf("a technician read a booking's conversation: %v", err)
	}

	// The mention is on Anna's list, once, until she has read it.
	items, _ := workshop.WaitingFor(ctx, pool, anna)
	if waitingKinds(t, items)["thread_mention"] != 1 {
		t.Fatalf("her list: %v", waitingKinds(t, items))
	}
	if items, _ := workshop.WaitingFor(ctx, pool, me); waitingKinds(t, items)["thread_mention"] != 0 {
		t.Errorf("the one who wrote it was told about it: %v", waitingKinds(t, items))
	}
	if err := workshop.MarkMentionsRead(ctx, pool, anna, workshop.ThreadVehicle, vehicleA); err != nil {
		t.Fatal(err)
	}
	items, _ = workshop.WaitingFor(ctx, pool, anna)
	if waitingKinds(t, items)["thread_mention"] != 0 {
		t.Errorf("after she read it: %v", waitingKinds(t, items))
	}

	// Only the author edits, only the newest version, and the old stays.
	if _, err := workshop.EditThreadMessage(ctx, pool, anna, first, "Mitt"); !errors.Is(err, workshop.ErrInvalid) {
		t.Errorf("somebody else edited it: %v", err)
	}
	second, err := workshop.EditThreadMessage(ctx, pool, me, first, "Kunden vill ha bilen före torsdag")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := workshop.EditThreadMessage(ctx, pool, me, first, "Igen"); !errors.Is(err, workshop.ErrInvalid) {
		t.Errorf("an old version edited again: %v", err)
	}
	got, _ := workshop.ThreadOf(ctx, pool, me, workshop.ThreadVehicle, vehicleA)
	if len(got) != 1 || got[0].ID != second || !got[0].Edited || got[0].Body != "Kunden vill ha bilen före torsdag" || len(got[0].Mentioned) != 1 {
		t.Fatalf("after the edit: %+v", got)
	}
	var versions int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM thread_messages WHERE record_id = $1`, vehicleA).Scan(&versions); err != nil || versions != 2 {
		t.Errorf("%d versions kept, %v", versions, err)
	}
}
