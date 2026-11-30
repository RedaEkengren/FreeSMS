package workshop_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/RedaEkengren/FreeSMS/internal/access"
	"github.com/RedaEkengren/FreeSMS/internal/workshop"
)

// The sign of a car says the asking price, the odometer and the equipment, the
// day it was printed, and nothing the shop keeps to itself; a car with no price
// gets a sign that has none rather than a number; a technician is refused.
func TestThePriceSignShowsTheOfferAndNothingTheShopKeepsToItself(t *testing.T) {
	pool := setup(t)
	ctx := context.Background()
	p := buy(t, pool, workshop.StockFromPurchase)
	if _, err := workshop.RecordStockCost(ctx, pool, buyerScope(), p.StockUnitID, workshop.NewStockCost{Kind: workshop.CostTransport,
		NetMinor: 345_678, VATRateBasis: 2500, IncurredOn: time.Now(), Note: "Hemlig anteckning"}); err != nil {
		t.Fatal(err)
	}
	if _, err := workshop.PriceSignOf(ctx, pool, everything(technician()), p.StockUnitID); !errors.Is(err, access.ErrForbidden) {
		t.Errorf("a technician read a price sign: %v", err)
	}
	bare, err := workshop.PriceSignOf(ctx, pool, everything(sales()), p.StockUnitID)
	if err != nil || bare.PriceGrossMinor != nil {
		t.Errorf("a car with no price: %+v, %v", bare, err)
	}
	price := int64(12_990_000)
	if err := workshop.SetListing(ctx, pool, sales(), p.StockUnitID, workshop.Listing{AskingPriceMinor: &price, Variant: "D4 Momentum",
		Fuel: "Diesel", VATDeductible: true, Equipment: []string{"Dragkrok"}}); err != nil {
		t.Fatal(err)
	}
	// The price is changed, and an older reading exists: the sign says the newest of each.
	price += 100_000
	if err := workshop.SetListing(ctx, pool, sales(), p.StockUnitID, workshop.Listing{AskingPriceMinor: &price, Variant: "D4 Momentum",
		Fuel: "Diesel", VATDeductible: true, Equipment: []string{"Dragkrok"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO odometer_readings (shop_id, vehicle_id, km, read_at, source, decreasing)
		SELECT $1, vehicle_id, 100000, clock_timestamp() - interval '30 days', 'service', false FROM stock_units WHERE id = $2`, shopID, p.StockUnitID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO odometer_readings (shop_id, vehicle_id, km, read_at, source, decreasing)
		SELECT $1, vehicle_id, 123456, clock_timestamp(), 'service', false FROM stock_units WHERE id = $2`, shopID, p.StockUnitID); err != nil {
		t.Fatal(err)
	}
	sign, err := workshop.PriceSignOf(ctx, pool, everything(sales()), p.StockUnitID)
	if err != nil || sign.PriceGrossMinor == nil || *sign.PriceGrossMinor != price || sign.Variant != "D4 Momentum" ||
		!sign.VATDeductible || sign.OdometerKm == nil || *sign.OdometerKm != 123456 || len(sign.Equipment) != 1 || time.Since(sign.PrintedAt) > time.Minute {
		t.Fatalf("the sign: %+v, %v", sign, err)
	}
	if _, err := workshop.PriceSignOf(ctx, pool, everything(sales()), "11111111-1111-1111-1111-111111111111"); !errors.Is(err, workshop.ErrNotFound) {
		t.Errorf("a car that is not there: %v", err)
	}
}
