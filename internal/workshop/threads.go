package workshop

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/RedaEkengren/FreeSMS/internal/access"
	"github.com/RedaEkengren/FreeSMS/internal/database"
)

// Conversations between colleagues, attached to a record (#238). Each kind of
// record has its own say about who may write on it, the same as the record's
// own page: a technician is on jobs and vehicles and never on a booking.

// The records a conversation can hang on.
const (
	ThreadJob           = "job"
	ThreadVehicle       = "vehicle"
	ThreadStockUnit     = "stock_unit"
	ThreadRentalBooking = "rental_booking"
)

var (
	errThreadBody    = fmt.Errorf("%w: write something, in 2000 characters or fewer", ErrInvalid)
	errThreadKind    = fmt.Errorf("%w: a conversation hangs on a job, a vehicle, a car in stock or a rental booking", ErrInvalid)
	errThreadMention = fmt.Errorf("%w: only somebody who works here can be mentioned", ErrInvalid)
	errThreadEdit    = fmt.Errorf("%w: only the one who wrote a message can change it, and only its newest version", ErrInvalid)
)

// threadTable maps a kind to the table its records are in, which is also how a
// record belonging to another shop is not found: row level security hides it.
var threadTable = map[string]string{
	ThreadJob: "work_orders", ThreadVehicle: "vehicles", ThreadStockUnit: "stock_units", ThreadRentalBooking: "rental_bookings",
}

// mayThread is the record's own rule for who talks about it.
func mayThread(scope access.Scope, kind string) error {
	switch kind {
	case ThreadJob:
		if err := scope.Require(access.Workshop); err != nil {
			return err
		}
		if !scope.Role.WorksInTheWorkshop() {
			return access.ErrForbidden
		}
	case ThreadVehicle:
		r := scope.Role
		if !r.WorksInTheWorkshop() && !r.SellsVehicles() && !r.BuysVehicles() && !r.HandsOverRentals() {
			return access.ErrForbidden
		}
	case ThreadStockUnit:
		if err := scope.Require(access.Dealer); err != nil {
			return err
		}
		if !scope.Role.BuysVehicles() && !scope.Role.SellsVehicles() {
			return access.ErrForbidden
		}
	case ThreadRentalBooking:
		if err := scope.Require(access.Rental); err != nil {
			return err
		}
		if !scope.Role.HandsOverRentals() {
			return access.ErrForbidden
		}
	default:
		return errThreadKind
	}
	return nil
}

// ThreadMessage is a message as it reads now: its newest version.
type ThreadMessage struct {
	ID        string
	Author    string
	AuthorID  string
	Body      string
	At        time.Time
	Edited    bool
	Mentioned []string
	// Previous versions, oldest first, for whoever wants to see what it said.
	Mine bool
}

func recordExistsTx(ctx context.Context, tx pgx.Tx, kind, id string) error {
	table, ok := threadTable[kind]
	if !ok {
		return errThreadKind
	}
	var one int
	err := tx.QueryRow(ctx, `SELECT 1 FROM `+table+` WHERE id = $1`, id).Scan(&one)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

// PostThreadMessage writes on a record and mentions colleagues by their user
// ids. A mention of somebody who does not work here is refused.
func PostThreadMessage(ctx context.Context, pool *pgxpool.Pool, scope access.Scope, kind, recordID, body string, mentions []string) (string, error) {
	if err := mayThread(scope, kind); err != nil {
		return "", err
	}
	if !looksLikeUUID(recordID) {
		return "", ErrNotFound
	}
	body = strings.TrimSpace(body)
	if body == "" || utf8.RuneCountInString(body) > 2000 {
		return "", errThreadBody
	}
	for _, m := range mentions {
		if !looksLikeUUID(m) {
			return "", errThreadMention
		}
	}
	var id string
	err := database.InScope(ctx, pool, scope, func(ctx context.Context, tx pgx.Tx) error {
		if err := recordExistsTx(ctx, tx, kind, recordID); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `
			INSERT INTO thread_messages (shop_id, record_kind, record_id, author_id, body)
			VALUES ($1, $2, $3, $4, $5) RETURNING id::text`, scope.ShopID, kind, recordID, scope.UserID, body).Scan(&id); err != nil {
			return err
		}
		for _, m := range mentions {
			if m == scope.UserID {
				continue
			}
			tag, err := tx.Exec(ctx, `
				INSERT INTO thread_mentions (shop_id, message_id, user_id)
				SELECT $1, $2, u.id FROM users u WHERE u.id = $3 AND u.active ON CONFLICT DO NOTHING`, scope.ShopID, id, m)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				var already int
				if err := tx.QueryRow(ctx, `SELECT count(*) FROM thread_mentions WHERE message_id = $1 AND user_id = $2`, id, m).Scan(&already); err != nil {
					return err
				}
				if already == 0 {
					return errThreadMention
				}
			}
		}
		return nil
	})
	return id, err
}

// EditThreadMessage writes a message again as its author: a new version beside
// the old, which stays. Only the newest version can be changed.
func EditThreadMessage(ctx context.Context, pool *pgxpool.Pool, scope access.Scope, messageID, body string) (string, error) {
	if !looksLikeUUID(messageID) {
		return "", ErrNotFound
	}
	body = strings.TrimSpace(body)
	if body == "" || utf8.RuneCountInString(body) > 2000 {
		return "", errThreadBody
	}
	var id string
	err := database.InScope(ctx, pool, scope, func(ctx context.Context, tx pgx.Tx) error {
		var kind, record, author string
		var replaced bool
		err := tx.QueryRow(ctx, `
			SELECT m.record_kind, m.record_id::text, m.author_id::text, EXISTS (SELECT 1 FROM thread_messages n WHERE n.supersedes = m.id)
			FROM thread_messages m WHERE m.id = $1`, messageID).Scan(&kind, &record, &author, &replaced)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if err := mayThread(scope, kind); err != nil {
			return err
		}
		if author != scope.UserID || replaced {
			return errThreadEdit
		}
		return tx.QueryRow(ctx, `
			INSERT INTO thread_messages (shop_id, record_kind, record_id, author_id, body, supersedes)
			VALUES ($1, $2, $3, $4, $5, $6) RETURNING id::text`, scope.ShopID, kind, record, scope.UserID, body, messageID).Scan(&id)
	})
	return id, err
}

// ThreadOf reads a record's conversation, oldest first, each message as it
// reads now. A technician reads a job's or a vehicle's, and the record's own
// rule decides for the others.
func ThreadOf(ctx context.Context, pool *pgxpool.Pool, scope access.Scope, kind, recordID string) ([]ThreadMessage, error) {
	if err := mayThread(scope, kind); err != nil {
		return nil, err
	}
	if !looksLikeUUID(recordID) {
		return nil, ErrNotFound
	}
	var out []ThreadMessage
	err := database.InScope(ctx, pool, scope, func(ctx context.Context, tx pgx.Tx) error {
		if err := recordExistsTx(ctx, tx, kind, recordID); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `
			SELECT m.id::text, p.display_name, m.author_id::text, m.body, coalesce(root.created_at, m.created_at), m.supersedes IS NOT NULL,
			       ARRAY(SELECT mp.display_name FROM thread_mentions t JOIN users mu ON mu.id = t.user_id JOIN people mp ON mp.id = mu.person_id
			              WHERE t.message_id = coalesce(root.id, m.id) ORDER BY mp.display_name)
			FROM thread_messages m
			JOIN users u ON u.id = m.author_id JOIN people p ON p.id = u.person_id
			LEFT JOIN LATERAL (
				WITH RECURSIVE chain AS (
					SELECT x.id, x.supersedes, x.created_at FROM thread_messages x WHERE x.id = m.id
					UNION ALL SELECT y.id, y.supersedes, y.created_at FROM thread_messages y JOIN chain c ON y.id = c.supersedes)
				SELECT id, created_at FROM chain WHERE supersedes IS NULL) root ON true
			WHERE m.record_kind = $1 AND m.record_id = $2
			  AND NOT EXISTS (SELECT 1 FROM thread_messages n WHERE n.supersedes = m.id)
			ORDER BY coalesce(root.created_at, m.created_at), m.id`, kind, recordID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var m ThreadMessage
			if err := rows.Scan(&m.ID, &m.Author, &m.AuthorID, &m.Body, &m.At, &m.Edited, &m.Mentioned); err != nil {
				return err
			}
			m.Mine = m.AuthorID == scope.UserID
			out = append(out, m)
		}
		return rows.Err()
	})
	return out, err
}

// MarkMentionsRead says the one reading has seen what they were mentioned in on
// this record, which takes it off their list.
func MarkMentionsRead(ctx context.Context, pool *pgxpool.Pool, scope access.Scope, kind, recordID string) error {
	if err := mayThread(scope, kind); err != nil {
		return err
	}
	if !looksLikeUUID(recordID) {
		return ErrNotFound
	}
	return database.InScope(ctx, pool, scope, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
			INSERT INTO thread_mention_reads (shop_id, mention_id)
			SELECT $1, t.id FROM thread_mentions t JOIN thread_messages m ON m.id = t.message_id
			WHERE t.user_id = $2 AND m.record_kind = $3 AND m.record_id = $4 ON CONFLICT DO NOTHING`, scope.ShopID, scope.UserID, kind, recordID)
		return err
	})
}

// mentionsWaiting is the queue's part (#158, #99): the records where a
// colleague mentioned the reader and it is unread -- one item per record, the
// newest first. It reads only the reader's own mentions.
func mentionsWaiting(ctx context.Context, pool *pgxpool.Pool, scope access.Scope) ([]ActionItem, error) {
	var out []ActionItem
	err := database.InScope(ctx, pool, scope, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT m.record_kind, m.record_id::text, p.display_name
			FROM thread_mentions t
			JOIN thread_messages m ON m.id = t.message_id
			JOIN users u ON u.id = m.author_id JOIN people p ON p.id = u.person_id
			WHERE t.user_id = $1
			  AND NOT EXISTS (SELECT 1 FROM thread_mention_reads r WHERE r.mention_id = t.id)
			ORDER BY m.created_at DESC LIMIT 20`, scope.UserID)
		if err != nil {
			return err
		}
		defer rows.Close()
		seen := map[string]bool{}
		for rows.Next() {
			var kind, id, who string
			if err := rows.Scan(&kind, &id, &who); err != nil {
				return err
			}
			if seen[kind+id] || mayThread(scope, kind) != nil {
				continue
			}
			seen[kind+id] = true
			out = append(out, ActionItem{Kind: "thread_mention", SubjectKind: "thread_" + kind, SubjectID: id, Text: who, Urgency: UrgencySoon})
		}
		return rows.Err()
	})
	return out, err
}

// Colleague is somebody a message can mention.
type Colleague struct {
	ID   string
	Name string
}

// Colleagues lists the people who work here and can be mentioned: names only,
// whichever role asks. They are the shop's own staff, never customers.
func Colleagues(ctx context.Context, pool *pgxpool.Pool, scope access.Scope) ([]Colleague, error) {
	var out []Colleague
	err := database.InScope(ctx, pool, scope, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT u.id::text, p.display_name FROM users u JOIN people p ON p.id = u.person_id
			WHERE u.active AND u.id <> $1 ORDER BY p.display_name`, scope.UserID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var c Colleague
			if err := rows.Scan(&c.ID, &c.Name); err != nil {
				return err
			}
			out = append(out, c)
		}
		return rows.Err()
	})
	return out, err
}
