# Recurring meetings

Status: resolved

## What

Asked for: "I want to have a way to make recurring calls."
The owner chose a Repeats choice when scheduling any meeting, in the calendar's Schedule dialog, rather than the standing meetings, which stay the attendance-tracked stand-ups.

## Decisions

Decision 65 in `spec.md`, and `docs/adr/0001-recurring-meetings.md` for the data model.
In short:

- **The rule** lives in `meeting_series` (migration 0063): every day, every weekday, weekly or every two weeks on picked days, monthly on the same date or the same weekday of the month; ends never, on a date, or after a count; in the organizer's own time zone.
- **Each occurrence is a meeting**, a row in `calls`, made up to a year ahead and kept so by an hourly sweep, so reminders, joining, the log, notes, guests and Google Calendar work on it unchanged.
- **This meeting / this and following / all meetings**, as in Google Calendar.
  All meetings applies the change made to the one edited, so a title changed on a moved occurrence does not drag the others to its time; a new time or rule makes the occurrences to come again.
  This and following ends the series the day before and starts a new one, carrying on its guests and guest link; a weekly series moved to another day moves its days.
- **Guests** get one invitation with an RRULE (and a VTIMEZONE), one link that opens the occurrence on or next, an override or a CANCEL by RECURRENCE-ID for one occurrence, and the whole series again with a higher SEQUENCE for a change to all.
- **Google Calendar** gets each occurrence as its own event.

Not supported: yearly rules, turning a meeting already scheduled into a series, and inviting a guest to one occurrence alone.

## Built

- `internal/recurrence`: the rule, its dates, its words and its RRULE.
- `internal/calendar/series.go`: scheduling a series, the sweep, edits and cancellations by scope.
- `internal/calls/series_guests.go`, `guest_invites.go`, `guest_email.go`: guests of a series, and its emails.
- `internal/mail/ics.go`: zones, RRULE, EXDATE, RECURRENCE-ID and several events in one calendar.
- `internal/gcal/sync.go`: says in each occurrence's description how it repeats.
- `web/src/features/calendar/RepeatControl.tsx`, `ScopeDialog.tsx`, `recurrence.ts`, and the Schedule and event dialogs, the calendar, the call list, the guest panel and the guest waiting room.

## Comments

2026-12-02, agent: built on branch `recurring-meetings`.
Verified: Go tests for the rule (daylight saving, the 31st, weekdays, count, until, every two weeks, nth and last weekday), the ICS read back, series scheduling, edits and cancellations by scope, the sweep with two replicas, reminders, permissions, guests and their emails, the call list, Google Calendar and the migration both ways.
Web: `recurrence.test.ts`.
Browser: `web/e2e/meetings.y-recurring.spec.ts`, and the whole suite with `make check`.
Looked at on a computer and a phone, light and dark: the Repeats control, the scope question, the calendar, the event dialog, the call list, the guest waiting room and the invitation email.

2026-12-13, audit: done, and live since e514dc9 (3 December).
`internal/recurrence`, `internal/calendar/series.go` (`ScheduleSeries:145`, `updateSeries:375`, `cancelSeries:586`, `SweepSeries:698`, run hourly from `cmd/teamup/main.go:966`), `internal/calls/series_guests.go`, `internal/mail/ics.go` (RRULE, VTIMEZONE, RECURRENCE-ID, EXDATE), `internal/gcal/sync.go:265-280`, migration `0063_meeting_series`, and `web/src/features/calendar/RepeatControl.tsx`, `ScopeDialog.tsx`, `recurrence.ts`.
Tests: `internal/recurrence/recurrence_test.go`, `internal/calendar/series_test.go` (TestAWeeklyMeetingIsOnEveryCalendarEveryWeekForAYear, TestTenOClockStaysTenOClockAcrossTheClocksChanging, TestEditingAndCancellingOneFollowingOrAll, TestTheSweepKeepsAYearAhead, TestThisAndFollowingMovedToAnotherDayMovesTheDays and others), `web/src/features/calendar/recurrence.test.ts`, `web/e2e/meetings.y-recurring.spec.ts`.
