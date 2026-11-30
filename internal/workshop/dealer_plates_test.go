package workshop_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/RedaEkengren/FreeSMS/internal/access"
	"github.com/RedaEkengren/FreeSMS/internal/workshop"
)

// A plate goes out on one car at a time and a car carries one plate; the licence
// has to be in date, the driver's licence last until the car is back, a plate
// lost cannot go; a plate answers who had it at a moment, with the driver only
// for those who may see a person; and a plate not back is on the queue.
func TestADealerPlateIsOutOnOneCarAndTheLogSaysWhoHadIt(t *testing.T) {
	pool := setup(t)
	ctx := context.Background()
	boss := everything(owner())
	today := time.Now()
	lic, err := workshop.AddDealerLicence(ctx, pool, boss, workshop.DealerLicence{Reference: "SL-1", ValidFrom: today.AddDate(-1, 0, 0), ValidTo: today.AddDate(0, 0, 20), Insurer: "Trygg", Policy: "P-9"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := workshop.AddDealerLicence(ctx, pool, everything(sales()), workshop.DealerLicence{Reference: "X", ValidFrom: today, ValidTo: today, Insurer: "i", Policy: "p"}); !errors.Is(err, access.ErrForbidden) {
		t.Errorf("a salesperson recorded a licence: %v", err)
	}
	if _, err := workshop.AddDealerLicence(ctx, pool, boss, workshop.DealerLicence{Reference: "X", ValidFrom: today, ValidTo: today.AddDate(0, 0, -1), Insurer: "i", Policy: "p"}); !errors.Is(err, workshop.ErrInvalid) {
		t.Errorf("a licence that ends before it starts: %v", err)
	}
	p1, err := workshop.AddDealerPlate(ctx, pool, boss, lic, "ha 123")
	if err != nil {
		t.Fatal(err)
	}
	p2, _ := workshop.AddDealerPlate(ctx, pool, boss, lic, "HA 124")
	if _, err := workshop.AddDealerPlate(ctx, pool, boss, lic, "HA123"); !errors.Is(err, workshop.ErrInvalid) {
		t.Errorf("the same plate twice: %v", err)
	}
	carA, carB := vehicleA, anotherCar(t, pool, "")
	driver, err := workshop.CreateParty(ctx, pool, boss, workshop.NewParty{Kind: "private", Name: "Dan Driver", Role: workshop.PartyRenter})
	if err != nil {
		t.Fatal(err)
	}
	back := time.Now().Add(2 * time.Hour)
	out := workshop.PlateHandOut{PlateID: p1, VehicleID: carA, DriverID: driver, Purpose: "test_drive", Expected: back, Category: "B", LicenceEnd: today.AddDate(5, 0, 0)}

	if _, err := workshop.HandOutPlate(ctx, pool, everything(technician()), out); !errors.Is(err, access.ErrForbidden) {
		t.Errorf("a technician handed out a plate: %v", err)
	}
	for name, bad := range map[string]func(*workshop.PlateHandOut){
		"no purpose":       func(h *workshop.PlateHandOut) { h.Purpose = "" },
		"no category":      func(h *workshop.PlateHandOut) { h.Category = "" },
		"back in the past": func(h *workshop.PlateHandOut) { h.Expected = time.Now().Add(-time.Hour) },
		"licence ends first": func(h *workshop.PlateHandOut) {
			h.LicenceEnd = time.Now().AddDate(0, 0, -1)
		},
	} {
		h := out
		bad(&h)
		if _, err := workshop.HandOutPlate(ctx, pool, everything(sales()), h); !errors.Is(err, workshop.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	use, err := workshop.HandOutPlate(ctx, pool, everything(sales()), out)
	if err != nil {
		t.Fatalf("handing out: %v", err)
	}
	// One plate, one car; one car, one plate.
	two := out
	two.VehicleID = carB
	if _, err := workshop.HandOutPlate(ctx, pool, everything(sales()), two); !errors.Is(err, workshop.ErrInvalid) {
		t.Errorf("a plate out on two cars: %v", err)
	}
	three := out
	three.PlateID = p2
	if _, err := workshop.HandOutPlate(ctx, pool, everything(sales()), three); !errors.Is(err, workshop.ErrInvalid) {
		t.Errorf("a car with two plates: %v", err)
	}

	// Who had it: the driver for those who see a person, nobody's name for the rest.
	at := time.Now().Add(time.Minute)
	got, err := workshop.WhoHadPlate(ctx, pool, everything(sales()), "HA 123", at)
	if err != nil || got == nil || got.ID != use {
		t.Fatalf("who had it: %+v, %v", got, err)
	}
	if want := map[bool]string{true: "Dan Driver", false: ""}[everything(sales()).Role.SeesCustomerPersonalData()]; got.Driver != want {
		t.Errorf("the salesperson was handed driver %q, want %q", got.Driver, want)
	}
	if named, err := workshop.WhoHadPlate(ctx, pool, boss, "HA 123", at); err != nil || named == nil || named.Driver != "Dan Driver" {
		t.Errorf("the owner reads the driver: %+v, %v", named, err)
	}
	if none, err := workshop.WhoHadPlate(ctx, pool, everything(sales()), "HA 123", time.Now().Add(-time.Hour)); err != nil || none != nil {
		t.Errorf("before it went out: %+v, %v", none, err)
	}
	if _, err := workshop.WhoHadPlate(ctx, pool, everything(technician()), "HA 123", at); !errors.Is(err, access.ErrForbidden) {
		t.Errorf("a technician read the plate log: %v", err)
	}

	// Late: on the queue; back with no reading is still back.
	if _, err := pool.Exec(ctx, `UPDATE dealer_plate_uses SET expected_back = clock_timestamp() - interval '1 minute' WHERE id = $1`, use); err != nil {
		t.Fatal(err)
	}
	items, _ := workshop.WaitingFor(ctx, pool, everything(sales()))
	if waitingKinds(t, items)["plate_overdue"] != 1 {
		t.Errorf("the queue: %v", waitingKinds(t, items))
	}
	if err := workshop.ReturnPlate(ctx, pool, everything(sales()), use, nil); err != nil {
		t.Fatal(err)
	}
	if err := workshop.ReturnPlate(ctx, pool, everything(sales()), use, nil); !errors.Is(err, workshop.ErrInvalid) {
		t.Errorf("a plate returned twice: %v", err)
	}
	items, _ = workshop.WaitingFor(ctx, pool, everything(sales()))
	if k := waitingKinds(t, items); k["plate_overdue"] != 0 || k["plate_licence_ends"] != 1 {
		t.Errorf("after it is back, a licence that ends in 20 days: %v", k)
	}

	// A lost plate cannot go; found, it can; an expired licence refuses.
	if err := workshop.MarkDealerPlate(ctx, pool, everything(sales()), p2, "lost", "Fell off"); err != nil {
		t.Fatal(err)
	}
	if _, err := workshop.HandOutPlate(ctx, pool, everything(sales()), three); !errors.Is(err, workshop.ErrInvalid) {
		t.Errorf("a lost plate went out: %v", err)
	}
	if err := workshop.MarkDealerPlate(ctx, pool, everything(sales()), p2, "found", "Found it"); err != nil {
		t.Fatal(err)
	}
	if _, err := workshop.HandOutPlate(ctx, pool, everything(sales()), three); err != nil {
		t.Errorf("a found plate: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE dealer_licences SET valid_to = current_date - 1`); err != nil {
		t.Fatal(err)
	}
	four := out
	four.PlateID, four.VehicleID = p1, carB
	if _, err := workshop.HandOutPlate(ctx, pool, everything(sales()), four); !errors.Is(err, workshop.ErrInvalid) {
		t.Errorf("an expired licence handed out a plate: %v", err)
	}
	items, _ = workshop.WaitingFor(ctx, pool, everything(sales()))
	if waitingKinds(t, items)["plate_licence_ended"] != 1 {
		t.Errorf("the queue: %v", waitingKinds(t, items))
	}
}
