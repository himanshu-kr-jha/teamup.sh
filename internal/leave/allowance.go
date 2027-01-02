package leave

// Leave types and allowances, the owner's decision of 29 November 2026.
//
// An administrator sets the types: Casual 12 days a year, Sick 6, Unpaid with
// no limit. A type's yearly days are earned a twelfth each month, credited on
// the 1st, over a January to December year, from the month the person joined
// (users.joined_on, or the month their account was made when that is not set),
// and never before January of the year the type was made: a type made in
// November earns the whole of that year, and nothing for the years before,
// when no leave was being recorded. A joining date still to come earns nothing
// until then. Unused days carry over into the next
// year up to the type's cap; 0 lets them lapse on 31 December. Somebody can be
// given their own yearly days for a type, and days can be added or taken away
// with a reason, each change kept with who made it.
//
// Only working days count, Monday to Friday unless the organization says
// otherwise, and never a holiday. A half day is half. Leave with no return date
// counts up to today. Asking beyond what is left is allowed; the request says
// by how much, for whoever decides it.

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	apperrors "github.com/teamup/teamup/pkg/errors"
)

// ── leave types ───────────────────────────────────────────────────────────

// Type is one kind of leave.
type Type struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
	// DaysPerYear is nil for no limit.
	DaysPerYear  *float64  `json:"daysPerYear"`
	CarryOverMax float64   `json:"carryOverMax"`
	Archived     bool      `json:"archived"`
	CreatedAt    time.Time `json:"createdAt"`
}

// TypeInput is what an administrator sends for a type.
type TypeInput struct {
	Name         string
	DaysPerYear  *float64
	CarryOverMax float64
	Archived     bool
}

// ErrTypeTaken is a second type with the same name.
var ErrTypeTaken = apperrors.New(apperrors.CodeConflict, "there is already a leave type with that name")

// Types is every leave type of the organization, archived last.
func (s *Service) Types(ctx context.Context, orgID uuid.UUID) ([]Type, error) {
	rows, err := s.db.Query(ctx, `
		SELECT id, name, days_per_year::float8, carry_over_max::float8, archived_at IS NOT NULL, created_at
		FROM leave_types WHERE org_id = $1
		ORDER BY archived_at IS NOT NULL, created_at, name
	`, orgID)
	if err != nil {
		return nil, fmt.Errorf("list leave types: %w", err)
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Type, error) {
		var t Type
		return t, row.Scan(&t.ID, &t.Name, &t.DaysPerYear, &t.CarryOverMax, &t.Archived, &t.CreatedAt)
	})
}

func checkDays(days float64, what string) error {
	if days < 0 || days > 366 {
		return badRequest(what + " has to be between 0 and 366 days")
	}
	if round2(days) != days {
		return badRequest(what + " can have at most two decimals")
	}
	return nil
}

func (in *TypeInput) normalize() error {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		return badRequest("name the type of leave")
	}
	if len([]rune(in.Name)) > 60 {
		return badRequest("keep the name under 60 characters")
	}
	if in.DaysPerYear != nil {
		if err := checkDays(*in.DaysPerYear, "days a year"); err != nil {
			return err
		}
	}
	if err := checkDays(in.CarryOverMax, "carry-over"); err != nil {
		return err
	}
	if in.DaysPerYear == nil {
		// Nothing is counted, so nothing carries over.
		in.CarryOverMax = 0
	}
	return nil
}

// AddType makes a type. The caller has checked the right.
func (s *Service) AddType(ctx context.Context, orgID, actor uuid.UUID, in TypeInput) (*Type, error) {
	if err := in.normalize(); err != nil {
		return nil, err
	}
	var id uuid.UUID
	err := s.db.QueryRow(ctx, `
		INSERT INTO leave_types (org_id, name, days_per_year, carry_over_max, created_by)
		SELECT $1::uuid, $2::varchar, $3::numeric, $4::numeric, $5::uuid
		WHERE NOT EXISTS (SELECT 1 FROM leave_types WHERE org_id = $1 AND lower(name) = lower($2::varchar) AND archived_at IS NULL)
		RETURNING id
	`, orgID, in.Name, in.DaysPerYear, in.CarryOverMax, actor).Scan(&id)
	if isNoRows(err) {
		return nil, ErrTypeTaken
	}
	if err != nil {
		return nil, fmt.Errorf("add leave type: %w", err)
	}
	return s.typeByID(ctx, orgID, id)
}

// ChangeType renames a type, changes its days, or archives it or brings it back.
func (s *Service) ChangeType(ctx context.Context, orgID, id uuid.UUID, in TypeInput) (*Type, error) {
	if err := in.normalize(); err != nil {
		return nil, err
	}
	var taken bool
	if err := s.db.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM leave_types WHERE org_id = $1 AND id <> $2 AND lower(name) = lower($3::varchar) AND archived_at IS NULL)
	`, orgID, id, in.Name).Scan(&taken); err != nil {
		return nil, fmt.Errorf("check leave type name: %w", err)
	}
	if taken && !in.Archived {
		return nil, ErrTypeTaken
	}
	tag, err := s.db.Exec(ctx, `
		UPDATE leave_types SET name = $3, days_per_year = $4, carry_over_max = $5,
		       archived_at = CASE WHEN $6::boolean THEN COALESCE(archived_at, NOW()) END
		WHERE id = $2 AND org_id = $1
	`, orgID, id, in.Name, in.DaysPerYear, in.CarryOverMax, in.Archived)
	if err != nil {
		return nil, fmt.Errorf("change leave type: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return nil, apperrors.ErrNotFound
	}
	return s.typeByID(ctx, orgID, id)
}

func (s *Service) typeByID(ctx context.Context, orgID, id uuid.UUID) (*Type, error) {
	var t Type
	err := s.db.QueryRow(ctx, `
		SELECT id, name, days_per_year::float8, carry_over_max::float8, archived_at IS NOT NULL, created_at
		FROM leave_types WHERE id = $1 AND org_id = $2
	`, id, orgID).Scan(&t.ID, &t.Name, &t.DaysPerYear, &t.CarryOverMax, &t.Archived, &t.CreatedAt)
	if isNoRows(err) {
		return nil, apperrors.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("read leave type: %w", err)
	}
	return &t, nil
}

// checkType is whether leave may be of typeID: one of the organization's types
// that can still be picked, or kept, the type it already had. Once the
// organization has types, new leave has to have one; until then none is
// counted. Leave from before types keeps having none.
func (s *Service) checkType(ctx context.Context, orgID uuid.UUID, typeID, had *uuid.UUID, isNew bool) error {
	if typeID == nil {
		if !isNew {
			return nil
		}
		var any bool
		if err := s.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM leave_types WHERE org_id = $1 AND archived_at IS NULL)`, orgID).Scan(&any); err != nil {
			return fmt.Errorf("check leave types: %w", err)
		}
		if any {
			return badRequest("pick a type of leave")
		}
		return nil
	}
	if had != nil && *had == *typeID {
		return nil
	}
	var archived bool
	err := s.db.QueryRow(ctx, `SELECT archived_at IS NOT NULL FROM leave_types WHERE id = $1 AND org_id = $2`, *typeID, orgID).Scan(&archived)
	if isNoRows(err) {
		return badRequest("that type of leave does not exist")
	}
	if err != nil {
		return fmt.Errorf("check leave type: %w", err)
	}
	if archived {
		return badRequest("that type of leave can no longer be picked")
	}
	return nil
}

// ── working days ──────────────────────────────────────────────────────────

// DefaultWorkingDays is Monday to Friday, ISO numbered.
var DefaultWorkingDays = []int{1, 2, 3, 4, 5}

// WorkingDays is the days of the week leave counts on, ISO numbered.
func (s *Service) WorkingDays(ctx context.Context, orgID uuid.UUID) ([]int, error) {
	var days []int16
	err := s.db.QueryRow(ctx, `SELECT working_days FROM leave_settings WHERE org_id = $1`, orgID).Scan(&days)
	if isNoRows(err) {
		return slices.Clone(DefaultWorkingDays), nil
	}
	if err != nil {
		return nil, fmt.Errorf("read working days: %w", err)
	}
	out := make([]int, len(days))
	for i, d := range days {
		out[i] = int(d)
	}
	return out, nil
}

// SetWorkingDays sets them. The caller has checked the right.
func (s *Service) SetWorkingDays(ctx context.Context, orgID, actor uuid.UUID, days []int) ([]int, error) {
	seen := map[int]bool{}
	clean := []int{}
	for _, d := range days {
		if d < 1 || d > 7 {
			return nil, badRequest("working days are 1 (Monday) to 7 (Sunday)")
		}
		if !seen[d] {
			seen[d] = true
			clean = append(clean, d)
		}
	}
	if len(clean) == 0 {
		return nil, badRequest("pick at least one working day")
	}
	sort.Ints(clean)
	if _, err := s.db.Exec(ctx, `
		INSERT INTO leave_settings (org_id, working_days, updated_by) VALUES ($1, $2, $3)
		ON CONFLICT (org_id) DO UPDATE SET working_days = $2, updated_by = $3, updated_at = NOW()
	`, orgID, clean, actor); err != nil {
		return nil, fmt.Errorf("set working days: %w", err)
	}
	return clean, nil
}

// rules is what decides whether a date counts: a working day that is not a
// holiday.
type rules struct {
	working  [8]bool // ISO weekday
	holidays map[string]bool
	today    string
}

func iso(d time.Weekday) int {
	if d == time.Sunday {
		return 7
	}
	return int(d)
}

func (s *Service) loadRules(ctx context.Context, orgID uuid.UUID) (*rules, error) {
	days, err := s.WorkingDays(ctx, orgID)
	if err != nil {
		return nil, err
	}
	r := &rules{holidays: map[string]bool{}, today: s.clock().UTC().Format(dateLayout)}
	for _, d := range days {
		r.working[d] = true
	}
	rows, err := s.db.Query(ctx, `SELECT on_date::text FROM org_holidays WHERE org_id = $1`, orgID)
	if err != nil {
		return nil, fmt.Errorf("load holidays: %w", err)
	}
	dates, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("load holidays: %w", err)
	}
	for _, d := range dates {
		r.holidays[d] = true
	}
	return r, nil
}

// span is the dates leave counts over: to today when it has no return date yet,
// or its first day when that is still to come.
func (r *rules) lastDay(start string, end *string) string {
	if end != nil {
		return *end
	}
	if r.today > start {
		return r.today
	}
	return start
}

// count is how many days leave from start to end counts for between from and
// to, inclusive.
func (r *rules) count(start string, end *string, part, from, to string) float64 {
	last := r.lastDay(start, end)
	if start < from {
		start = from
	}
	if last > to {
		last = to
	}
	first, err1 := time.Parse(dateLayout, start)
	stop, err2 := time.Parse(dateLayout, last)
	if err1 != nil || err2 != nil {
		return 0
	}
	per := 1.0
	if part != PartFull {
		per = 0.5
	}
	total := 0.0
	for d := first; !d.After(stop); d = d.AddDate(0, 0, 1) {
		if r.working[iso(d.Weekday())] && !r.holidays[d.Format(dateLayout)] {
			total += per
		}
	}
	return total
}

func (r *rules) countAll(start string, end *string, part string) float64 {
	return r.count(start, end, part, "0001-01-01", "9999-12-31")
}

// countDays fills in how many days each record counts for.
func (s *Service) countDays(ctx context.Context, orgID uuid.UUID, list []Leave) error {
	if len(list) == 0 {
		return nil
	}
	r, err := s.loadRules(ctx, orgID)
	if err != nil {
		return err
	}
	for i := range list {
		n := r.countAll(list[i].StartsOn, list[i].EndsOn, list[i].Part)
		list[i].Days = &n
	}
	return nil
}

// ── balances ──────────────────────────────────────────────────────────────

// Balance is one person's standing in one type of leave for a year.
type Balance struct {
	TypeID   uuid.UUID `json:"typeId"`
	TypeName string    `json:"typeName"`
	// DaysPerYear is what they earn a year, nil for no limit. Own is whether it
	// is theirs alone rather than the type's.
	DaysPerYear  *float64 `json:"daysPerYear"`
	Own          bool     `json:"own"`
	CarryOverMax float64  `json:"carryOverMax"`
	Carried      float64  `json:"carried"`
	Earned       float64  `json:"earned"`
	Adjustments  float64  `json:"adjustments"`
	Used         float64  `json:"used"`
	Pending      float64  `json:"pending"`
	// Left is what is left after what is used and asked for; nil for no limit.
	Left *float64 `json:"left"`
}

// Quote is what one stretch of leave does to an allowance.
type Quote struct {
	Days float64 `json:"days"`
	// Left is what will be left once it is taken, nil when nothing is counted.
	Left *float64 `json:"left"`
	// OverBy is how far it goes beyond what is left, 0 when it fits.
	OverBy float64 `json:"overBy"`
	// Allowance is the type's days a year for this person, nil for no limit:
	// the "of 12" in "9 of 12 left after this".
	Allowance *float64 `json:"allowance,omitempty"`
}

type ledgerRecord struct {
	id      uuid.UUID
	start   string
	end     *string
	part    string
	pending bool
}

// ledger is everything about one person and one type that a balance is
// worked out from.
type ledger struct {
	typ     Type
	rate    *float64 // nil for no limit
	own     bool
	startYM int // the first month earned, as year*12 + month - 1
	adjust  map[int]float64
	records []ledgerRecord
	rules   *rules
	carry   map[int]float64
}

func monthIndex(t time.Time) int { return t.Year()*12 + int(t.Month()) - 1 }

// earned is what was earned in year by the end of month through (1 to 12).
func (l *ledger) earned(year, through int) float64 {
	if l.rate == nil {
		return 0
	}
	months := 0
	for m := 1; m <= through; m++ {
		if year*12+m-1 >= l.startYM {
			months++
		}
	}
	return round2(*l.rate * float64(months) / 12)
}

// used is what counts against year, pending too if asked, less except.
func (l *ledger) used(year int, pending bool, except *uuid.UUID) float64 {
	from, to := fmt.Sprintf("%04d-01-01", year), fmt.Sprintf("%04d-12-31", year)
	total := 0.0
	for _, r := range l.records {
		if r.pending != pending || (except != nil && r.id == *except) {
			continue
		}
		total += l.rules.count(r.start, r.end, r.part, from, to)
	}
	return total
}

func (l *ledger) firstYear() int {
	first := l.startYM / 12
	for y := range l.adjust {
		if y < first {
			first = y
		}
	}
	return first
}

// carried is what came over from the year before: what was left at its end,
// approved leave taken, up to the cap, and never below nothing.
func (l *ledger) carried(year int) float64 {
	if l.rate == nil || year <= l.firstYear() {
		return 0
	}
	if v, ok := l.carry[year]; ok {
		return v
	}
	prev := year - 1
	left := l.carried(prev) + l.earned(prev, 12) + l.adjust[prev] - l.used(prev, false, nil)
	v := round2(min(max(left, 0), l.typ.CarryOverMax))
	l.carry[year] = v
	return v
}

// through is the month a year's earning is counted to: all of a past year, this
// month of this one, and for leave in a month to come, that month, since the
// days will have been earned by then.
func (l *ledger) through(year, month int) int {
	today, _ := time.Parse(dateLayout, l.rules.today)
	switch {
	case year < today.Year():
		return 12
	case year > today.Year():
		return month
	default:
		return max(int(today.Month()), month)
	}
}

func (l *ledger) balance(year int) Balance {
	b := Balance{TypeID: l.typ.ID, TypeName: l.typ.Name, DaysPerYear: l.rate, Own: l.own, CarryOverMax: l.typ.CarryOverMax}
	b.Used = round2(l.used(year, false, nil))
	b.Pending = round2(l.used(year, true, nil))
	if l.rate == nil {
		return b
	}
	b.Carried = l.carried(year)
	b.Earned = l.earned(year, l.through(year, 1))
	b.Adjustments = round2(l.adjust[year])
	left := round2(b.Carried + b.Earned + b.Adjustments - b.Used - b.Pending)
	b.Left = &left
	return b
}

// quote is what leave from start to end does to the allowance, besides except,
// which is the record itself when it is already stored. Each year it touches is
// checked against that year's allowance by the end of its last month in it.
func (l *ledger) quote(start string, end *string, part string, except *uuid.UUID) Quote {
	q := Quote{Days: round2(l.rules.countAll(start, end, part))}
	if l.rate == nil {
		return q
	}
	rate := *l.rate
	q.Allowance = &rate
	last := l.rules.lastDay(start, end)
	first, _ := time.Parse(dateLayout, start)
	stop, _ := time.Parse(dateLayout, last)
	for year := first.Year(); year <= stop.Year(); year++ {
		from, to := fmt.Sprintf("%04d-01-01", year), fmt.Sprintf("%04d-12-31", year)
		days := l.rules.count(start, end, part, from, to)
		month := 12
		if year == stop.Year() {
			month = int(stop.Month())
		}
		available := l.carried(year) + l.earned(year, l.through(year, month)) + l.adjust[year] -
			l.used(year, false, except) - l.used(year, true, except)
		left := round2(available - days)
		q.Left = &left
		if left < 0 {
			q.OverBy = round2(q.OverBy - left)
		}
	}
	return q
}

// ledgers loads every ledger for these people, for every type that is not
// archived, plus any archived ones named in also.
func (s *Service) ledgers(ctx context.Context, orgID uuid.UUID, people []uuid.UUID, also []uuid.UUID) (map[uuid.UUID]map[uuid.UUID]*ledger, error) {
	out := map[uuid.UUID]map[uuid.UUID]*ledger{}
	types, err := s.Types(ctx, orgID)
	if err != nil {
		return nil, err
	}
	kept := types[:0]
	for _, t := range types {
		if !t.Archived || slices.Contains(also, t.ID) {
			kept = append(kept, t)
		}
	}
	types = kept
	if len(types) == 0 || len(people) == 0 {
		return out, nil
	}
	r, err := s.loadRules(ctx, orgID)
	if err != nil {
		return nil, err
	}

	// Earning starts in the month somebody joined, or, with no joining date
	// set, the month their account was made.
	joined := map[uuid.UUID]time.Time{}
	rows, err := s.db.Query(ctx, `
		SELECT id, COALESCE(joined_on::timestamp, created_at AT TIME ZONE 'UTC') FROM users WHERE org_id = $1 AND id = ANY($2)
	`, orgID, people)
	if err != nil {
		return nil, fmt.Errorf("read who joined when: %w", err)
	}
	for rows.Next() {
		var id uuid.UUID
		var at time.Time
		if err := rows.Scan(&id, &at); err != nil {
			rows.Close()
			return nil, err
		}
		joined[id] = at.UTC()
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	type key struct{ user, typ uuid.UUID }
	rates := map[key]*float64{}
	rows, err = s.db.Query(ctx, `
		SELECT DISTINCT ON (user_id, type_id) user_id, type_id, days::float8
		FROM leave_allowance_changes WHERE org_id = $1 AND user_id = ANY($2) AND kind = 'rate'
		ORDER BY user_id, type_id, created_at DESC, id DESC
	`, orgID, people)
	if err != nil {
		return nil, fmt.Errorf("read allowances: %w", err)
	}
	for rows.Next() {
		var k key
		var days *float64
		if err := rows.Scan(&k.user, &k.typ, &days); err != nil {
			rows.Close()
			return nil, err
		}
		if days != nil {
			rates[k] = days
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	adjust := map[key]map[int]float64{}
	rows, err = s.db.Query(ctx, `
		SELECT user_id, type_id, leave_year, SUM(days)::float8
		FROM leave_allowance_changes WHERE org_id = $1 AND user_id = ANY($2) AND kind = 'adjustment'
		GROUP BY user_id, type_id, leave_year
	`, orgID, people)
	if err != nil {
		return nil, fmt.Errorf("read adjustments: %w", err)
	}
	for rows.Next() {
		var k key
		var year int
		var days float64
		if err := rows.Scan(&k.user, &k.typ, &year, &days); err != nil {
			rows.Close()
			return nil, err
		}
		if adjust[k] == nil {
			adjust[k] = map[int]float64{}
		}
		adjust[k][year] = days
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	records := map[key][]ledgerRecord{}
	rows, err = s.db.Query(ctx, `
		SELECT l.id, l.user_id, l.type_id, l.starts_on::text, l.ends_on::text, l.part, l.status = 'pending'
		FROM leave_periods l
		WHERE l.org_id = $1 AND l.user_id = ANY($2) AND l.type_id IS NOT NULL AND `+counts, orgID, people)
	if err != nil {
		return nil, fmt.Errorf("read leave taken: %w", err)
	}
	for rows.Next() {
		var k key
		var rec ledgerRecord
		if err := rows.Scan(&rec.id, &k.user, &k.typ, &rec.start, &rec.end, &rec.part, &rec.pending); err != nil {
			rows.Close()
			return nil, err
		}
		records[k] = append(records[k], rec)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	for _, user := range people {
		join, ok := joined[user]
		if !ok {
			continue
		}
		out[user] = map[uuid.UUID]*ledger{}
		for _, t := range types {
			k := key{user, t.ID}
			// A type earns from January of the year it was made, not before.
			l := &ledger{typ: t, rate: t.DaysPerYear, startYM: max(monthIndex(join), t.CreatedAt.UTC().Year()*12),
				adjust: adjust[k], records: records[k], rules: r, carry: map[int]float64{}}
			if l.adjust == nil {
				l.adjust = map[int]float64{}
			}
			if own, ok := rates[k]; ok && t.DaysPerYear != nil {
				l.rate, l.own = own, true
			}
			out[user][t.ID] = l
		}
	}
	return out, nil
}

// thisYear is the leave year today falls in.
func (s *Service) thisYear() int { return s.clock().UTC().Year() }

// Balances is somebody's balance in every type for a year, for whoever may see
// their leave.
func (s *Service) Balances(ctx context.Context, orgID uuid.UUID, a Actor, userID uuid.UUID, year int) ([]Balance, error) {
	ok, err := s.mayManage(ctx, orgID, a, userID)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, apperrors.ErrNotFound
	}
	all, err := s.balancesOf(ctx, orgID, []uuid.UUID{userID}, year)
	if err != nil {
		return nil, err
	}
	return all[userID], nil
}

func (s *Service) balancesOf(ctx context.Context, orgID uuid.UUID, people []uuid.UUID, year int) (map[uuid.UUID][]Balance, error) {
	ledgers, err := s.ledgers(ctx, orgID, people, nil)
	if err != nil {
		return nil, err
	}
	types, err := s.Types(ctx, orgID)
	if err != nil {
		return nil, err
	}
	out := map[uuid.UUID][]Balance{}
	for _, p := range people {
		out[p] = []Balance{}
		for _, t := range types {
			if l, ok := ledgers[p][t.ID]; ok {
				out[p] = append(out[p], l.balance(year))
			}
		}
	}
	return out, nil
}

// PersonBalances is one person's line in the organization's table.
type PersonBalances struct {
	UserID uuid.UUID `json:"userId"`
	Name   string    `json:"name"`
	// JoinedOn is their joining date, nil when it is not set; AccountOn is the
	// day their account was made, which earning counts from instead.
	JoinedOn  *string   `json:"joinedOn"`
	AccountOn string    `json:"accountOn"`
	Balances  []Balance `json:"balances"`
}

// AllBalances is everybody's balances for a year. The caller has checked the
// right.
func (s *Service) AllBalances(ctx context.Context, orgID uuid.UUID, year int) ([]PersonBalances, error) {
	rows, err := s.db.Query(ctx, `
		SELECT id, name, joined_on::text, (created_at AT TIME ZONE 'UTC')::date::text
		FROM users WHERE org_id = $1 AND deleted_at IS NULL AND COALESCE(is_active, true) ORDER BY name, id
	`, orgID)
	if err != nil {
		return nil, fmt.Errorf("list people: %w", err)
	}
	people, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (PersonBalances, error) {
		var p PersonBalances
		return p, row.Scan(&p.UserID, &p.Name, &p.JoinedOn, &p.AccountOn)
	})
	if err != nil {
		return nil, fmt.Errorf("list people: %w", err)
	}
	ids := make([]uuid.UUID, len(people))
	for i, p := range people {
		ids[i] = p.UserID
	}
	all, err := s.balancesOf(ctx, orgID, ids, year)
	if err != nil {
		return nil, err
	}
	for i := range people {
		people[i].Balances = all[people[i].UserID]
	}
	return people, nil
}

// QuoteInput is leave somebody is thinking of asking for, or changing.
type QuoteInput struct {
	UserID   uuid.UUID
	TypeID   *uuid.UUID
	StartsOn string
	EndsOn   *string
	Part     string
	// Except is the record being changed, so it is not counted twice.
	Except *uuid.UUID
}

// QuoteFor is what leave would do to somebody's allowance, for the form that
// asks for it.
func (s *Service) QuoteFor(ctx context.Context, orgID uuid.UUID, a Actor, in QuoteInput) (*Quote, error) {
	draft := Input{UserID: in.UserID, StartsOn: in.StartsOn, EndsOn: in.EndsOn, Part: in.Part}
	if err := s.normalize(&draft); err != nil {
		return nil, err
	}
	ok, err := s.mayManage(ctx, orgID, a, in.UserID)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, apperrors.ErrNotFound
	}
	if in.TypeID == nil {
		r, err := s.loadRules(ctx, orgID)
		if err != nil {
			return nil, err
		}
		return &Quote{Days: round2(r.countAll(draft.StartsOn, draft.EndsOn, draft.Part))}, nil
	}
	ledgers, err := s.ledgers(ctx, orgID, []uuid.UUID{in.UserID}, []uuid.UUID{*in.TypeID})
	if err != nil {
		return nil, err
	}
	l, ok := ledgers[in.UserID][*in.TypeID]
	if !ok {
		return nil, badRequest("that type of leave does not exist")
	}
	q := l.quote(draft.StartsOn, draft.EndsOn, draft.Part, in.Except)
	return &q, nil
}

// quoteRecords is what each stored record does to its person's allowance.
func (s *Service) quoteRecords(ctx context.Context, orgID uuid.UUID, list []Leave) ([]Quote, error) {
	out := make([]Quote, len(list))
	if len(list) == 0 {
		return out, nil
	}
	var people, types []uuid.UUID
	for _, l := range list {
		if !slices.Contains(people, l.UserID) {
			people = append(people, l.UserID)
		}
		if l.TypeID != nil && !slices.Contains(types, *l.TypeID) {
			types = append(types, *l.TypeID)
		}
	}
	ledgers, err := s.ledgers(ctx, orgID, people, types)
	if err != nil {
		return nil, err
	}
	r, err := s.loadRules(ctx, orgID)
	if err != nil {
		return nil, err
	}
	for i, l := range list {
		id := l.ID
		if l.TypeID != nil {
			if led, ok := ledgers[l.UserID][*l.TypeID]; ok {
				out[i] = led.quote(l.StartsOn, l.EndsOn, l.Part, &id)
				continue
			}
		}
		out[i] = Quote{Days: round2(r.countAll(l.StartsOn, l.EndsOn, l.Part))}
	}
	return out, nil
}

// ── one person's allowance ────────────────────────────────────────────────

// AllowanceChange is one change to somebody's allowance, kept for good.
type AllowanceChange struct {
	ID       uuid.UUID `json:"id"`
	TypeID   uuid.UUID `json:"typeId"`
	TypeName string    `json:"typeName"`
	// Kind is rate, their own yearly days (nil Days is back to the type's), or
	// adjustment, days added or taken away.
	Kind   string    `json:"kind"`
	Days   *float64  `json:"days"`
	Year   int       `json:"year"`
	Reason string    `json:"reason"`
	Actor  *Person   `json:"actor"`
	At     time.Time `json:"at"`
}

// AllowanceInput is a change an approver or administrator makes.
type AllowanceInput struct {
	UserID uuid.UUID
	TypeID uuid.UUID
	Days   *float64
	Year   int
	Reason string
}

func (s *Service) checkAllowance(ctx context.Context, orgID uuid.UUID, in *AllowanceInput) (*Type, error) {
	in.Reason = strings.TrimSpace(in.Reason)
	if len([]rune(in.Reason)) > maxNote {
		return nil, badRequest("keep the reason under 200 characters")
	}
	member, err := s.inOrg(ctx, orgID, in.UserID)
	if err != nil {
		return nil, err
	}
	if !member {
		return nil, apperrors.ErrNotFound
	}
	t, err := s.typeByID(ctx, orgID, in.TypeID)
	if err != nil {
		return nil, err
	}
	if in.Year == 0 {
		in.Year = s.thisYear()
	}
	if in.Year < s.thisYear()-1 || in.Year > s.thisYear()+1 {
		return nil, badRequest("an adjustment is for last year, this year or next")
	}
	return t, nil
}

// SetRate gives somebody their own yearly days for a type, or with nil days
// puts them back on the type's. The caller has checked the right.
func (s *Service) SetRate(ctx context.Context, orgID, actor uuid.UUID, in AllowanceInput) error {
	t, err := s.checkAllowance(ctx, orgID, &in)
	if err != nil {
		return err
	}
	if t.DaysPerYear == nil {
		return badRequest("this type has no limit, so there is nothing to set")
	}
	if in.Days != nil {
		if err := checkDays(*in.Days, "days a year"); err != nil {
			return err
		}
	}
	return s.addAllowanceChange(ctx, orgID, actor, "rate", in)
}

// Adjust adds days to somebody's allowance, or takes them away, with a reason.
// The caller has checked the right.
func (s *Service) Adjust(ctx context.Context, orgID, actor uuid.UUID, in AllowanceInput) error {
	t, err := s.checkAllowance(ctx, orgID, &in)
	if err != nil {
		return err
	}
	if t.DaysPerYear == nil {
		return badRequest("this type has no limit, so there is nothing to adjust")
	}
	if in.Days == nil || *in.Days == 0 {
		return badRequest("say how many days to add or take away")
	}
	if err := checkDays(max(*in.Days, -*in.Days), "an adjustment"); err != nil {
		return err
	}
	if in.Reason == "" {
		return badRequest("say why, such as an opening balance or a weekend worked")
	}
	return s.addAllowanceChange(ctx, orgID, actor, "adjustment", in)
}

func (s *Service) addAllowanceChange(ctx context.Context, orgID, actor uuid.UUID, kind string, in AllowanceInput) error {
	if _, err := s.db.Exec(ctx, `
		INSERT INTO leave_allowance_changes (org_id, user_id, type_id, kind, days, leave_year, reason, actor_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
	`, orgID, in.UserID, in.TypeID, kind, in.Days, in.Year, in.Reason, actor); err != nil {
		return fmt.Errorf("change allowance: %w", err)
	}
	return nil
}

// AllowanceHistory is every change to somebody's allowances, newest first, for
// whoever may see their leave.
func (s *Service) AllowanceHistory(ctx context.Context, orgID uuid.UUID, a Actor, userID uuid.UUID) ([]AllowanceChange, error) {
	ok, err := s.mayManage(ctx, orgID, a, userID)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, apperrors.ErrNotFound
	}
	rows, err := s.db.Query(ctx, `
		SELECT c.id, c.type_id, t.name, c.kind, c.days::float8, c.leave_year, c.reason, c.actor_id, COALESCE(u.name, ''), c.created_at
		FROM leave_allowance_changes c
		JOIN leave_types t ON t.id = c.type_id
		LEFT JOIN users u ON u.id = c.actor_id
		WHERE c.org_id = $1 AND c.user_id = $2
		ORDER BY c.created_at DESC, c.id DESC
	`, orgID, userID)
	if err != nil {
		return nil, fmt.Errorf("list allowance changes: %w", err)
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (AllowanceChange, error) {
		var c AllowanceChange
		var actor *uuid.UUID
		var name string
		err := row.Scan(&c.ID, &c.TypeID, &c.TypeName, &c.Kind, &c.Days, &c.Year, &c.Reason, &actor, &name, &c.At)
		c.Actor = person(actor, name)
		return c, err
	})
}

// ── joining date ──────────────────────────────────────────────────────────

// Joining is when somebody joined, which leave is earned from.
type Joining struct {
	// JoinedOn is nil when it is not set.
	JoinedOn *string `json:"joinedOn"`
	// AccountOn is the day their account was made, which earning counts from
	// when there is no joining date.
	AccountOn string `json:"accountOn"`
}

// JoiningOf is somebody's joining date, for whoever may see their leave.
func (s *Service) JoiningOf(ctx context.Context, orgID uuid.UUID, a Actor, userID uuid.UUID) (*Joining, error) {
	ok, err := s.mayManage(ctx, orgID, a, userID)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, apperrors.ErrNotFound
	}
	var j Joining
	err = s.db.QueryRow(ctx, `
		SELECT joined_on::text, (created_at AT TIME ZONE 'UTC')::date::text FROM users WHERE id = $1 AND org_id = $2
	`, userID, orgID).Scan(&j.JoinedOn, &j.AccountOn)
	if isNoRows(err) {
		return nil, apperrors.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("read joining date: %w", err)
	}
	return &j, nil
}

// SetJoining sets somebody's joining date, or with nil clears it. It may be up
// to a year ahead, for somebody about to start, and not before 1970. The caller
// has checked the right.
func (s *Service) SetJoining(ctx context.Context, orgID, userID uuid.UUID, joinedOn *string) (*Joining, error) {
	if joinedOn != nil {
		d, err := parseDate(*joinedOn, "the joining date")
		if err != nil {
			return nil, err
		}
		if d.Year() < 1970 {
			return nil, badRequest("the joining date cannot be before 1970")
		}
		if d.After(s.clock().UTC().AddDate(1, 0, 0)) {
			return nil, badRequest("the joining date can be at most a year ahead")
		}
	}
	member, err := s.inOrg(ctx, orgID, userID)
	if err != nil {
		return nil, err
	}
	if !member {
		return nil, apperrors.ErrNotFound
	}
	if _, err := s.db.Exec(ctx, `UPDATE users SET joined_on = $3::date, updated_at = NOW() WHERE id = $1 AND org_id = $2`,
		userID, orgID, joinedOn); err != nil {
		return nil, fmt.Errorf("set joining date: %w", err)
	}
	return s.JoiningOf(ctx, orgID, Actor{ID: userID}, userID)
}
