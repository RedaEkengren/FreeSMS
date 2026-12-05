package workshop

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/RedaEkengren/FreeSMS/internal/access"
	"github.com/RedaEkengren/FreeSMS/internal/database"
)

// PriceSign is what the windscreen sign of a stock car says: what the buyer is
// told and nothing the shop keeps to itself -- no purchase price, no costs, no
// margin, no notes (#188). It carries the day it was printed, so a sign that
// outlives a price change can be told from the car's page.
type PriceSign struct {
	UnitID                 string
	Make, Model            string
	ModelYear              *int16
	Variant, Fuel, Gearbox string
	Colour                 string
	OdometerKm             *int64
	PriceGrossMinor        *int64
	VATDeductible          bool
	Equipment              []string
	PrintedAt              time.Time
}

// Km is the odometer reading as a number, 0 when there is none. The sign
// printed the pointer itself once: "0x149658639708 km" in a windscreen.
func (s PriceSign) Km() int64 {
	if s.OdometerKm == nil {
		return 0
	}
	return *s.OdometerKm
}

// PriceSignOf reads the sign of a car that is for sale. For whoever buys or
// sells cars. A car with no asking price gets a sign that says so rather than
// a made-up number.
func PriceSignOf(ctx context.Context, pool *pgxpool.Pool, scope access.Scope, unitID string) (PriceSign, error) {
	if !scope.Role.BuysVehicles() && !scope.Role.SellsVehicles() {
		return PriceSign{}, access.ErrForbidden
	}
	if err := scope.Require(access.Dealer); err != nil {
		return PriceSign{}, err
	}
	if !looksLikeUUID(unitID) {
		return PriceSign{}, ErrNotFound
	}
	var s PriceSign
	err := database.InScope(ctx, pool, scope, func(ctx context.Context, tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `
			SELECT u.id::text, coalesce(v.make, ''), coalesce(v.model, ''), v.model_year,
			       (SELECT o.km FROM odometer_readings o WHERE o.vehicle_id = v.id AND NOT o.decreasing ORDER BY o.read_at DESC, o.id DESC LIMIT 1)
			FROM stock_units u JOIN vehicles v ON v.id = u.vehicle_id WHERE u.id = $1`, unitID).Scan(
			&s.UnitID, &s.Make, &s.Model, &s.ModelYear, &s.OdometerKm)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		err = tx.QueryRow(ctx, `
			SELECT asking_price_minor, coalesce(variant, ''), coalesce(fuel, ''), coalesce(gearbox, ''), coalesce(colour, ''), vat_deductible, equipment
			FROM stock_listings WHERE stock_unit_id = $1 ORDER BY created_at DESC, id DESC LIMIT 1`, unitID).Scan(
			&s.PriceGrossMinor, &s.Variant, &s.Fuel, &s.Gearbox, &s.Colour, &s.VATDeductible, &s.Equipment)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return err
	})
	s.PrintedAt = time.Now()
	return s, err
}
