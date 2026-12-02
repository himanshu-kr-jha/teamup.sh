# 1. Recurring meetings: a series rule and a year of real occurrences

Date: 2026-12-02

Status: accepted

## Context

The owner asked for a way to make recurring calls, chosen as a Repeats choice on any scheduled meeting.
Standing meetings (`internal/calls/standing*.go`) stay as they are: they are the stand-ups with an attendance register, and they make one call row a day on demand when somebody joins.
A recurring meeting has no register.
Each occurrence has to be everything a one-off meeting is today: on the calendar of the organizer and every invitee, reminded five minutes before, joinable, with its own call log, notes, minutes, guests and note-taker setting, and kept in step with Google Calendar.
Any one occurrence can be moved or cancelled on its own, and "this and following" splits the series, as in Google Calendar.
Guests from outside get one invitation for the series, as RFC 5545 expects (an RRULE, with RECURRENCE-ID overrides and EXDATE or CANCEL for exceptions).

## Decision

A series is a row in `meeting_series` (migration 0063): the rule, the first occurrence's local date and time, the meeting's own time zone, the duration, how it ends, the note-taker switch, and who is invited (`meeting_series_invitees`).
The rule is a small subset of RFC 5545 that a person picks from a list, implemented in `internal/recurrence`: every day or every n days, weekly or every n weeks on chosen days, monthly on the same date or on the same weekday of the month (the second Tuesday, the last Friday), ending never, on a date or after a count.
Times are local to the series' zone, so 10:00 stays 10:00 across daylight saving.

Every occurrence is an ordinary scheduled meeting: a row in `calls` with `scheduled_start` and `scheduled_end`, its own `call_participants`, plus `series_id` and `recurrence_id`, the start the rule gave it.
Occurrences are made ahead up to a rolling horizon of one year: when the series is made, and then by a sweep (`calendar.SweepSeries`, run hourly on every replica) that extends each series once a day.
A unique index on `(series_id, recurrence_id)` makes the sweep safe to run on several replicas at once, and a row lock on the series makes changes and sweeps take turns.

An override or a cancellation of one occurrence is recorded on its row: a row whose times differ from its `recurrence_id` was moved, and a cancelled row is an exception.
Changing all meetings changes the series and every occurrence still to come; a new time or rule makes the occurrences to come again from the new rule, which, as in Google Calendar, undoes any of them moved or cancelled on their own.
Changing this and the following meetings ends the series the day before, removes its occurrences still to come from there, and starts a new series with the edited values; a count carries on as the number of meetings left.

The guest link and email invitations of a recurring meeting belong to the series (`meeting_series_guest_links`, `meeting_series_guest_invites`).
The link opens whichever occurrence is on or next; it is shared with the series that carries a split on, so a link a guest already has keeps working.
Each series has its own iCalendar UID and a SEQUENCE per guest that goes up with every email.

Google Calendar receives each occurrence as an event of its own, through the same push as any meeting (within its 120-day window).
That path already handles moves, cancellations and people coming and going for each meeting, and needs no translation of TeamUp's exceptions into Google's recurring-event instances, so the two can never disagree about which occurrences exist.
The cost is one event per occurrence in that window, each written once and then only when it changes.

## Consequences

Everything that works on a scheduled meeting works on an occurrence without change: reminders, joining and reopening, the knock, the call log, notes and minutes, busy and conflicts, the call list, Google Calendar.
The price is rows: a daily series holds about 365 call rows and 365 times its invitees in participants, which PostgreSQL handles easily; materialising years of rows was rejected.
Lists of calls show a series by its next occurrence, not by the year of them to come.
Occurrences beyond the horizon do not exist yet, so nothing can be done to them until the sweep makes them; the calendar shows at most 92 days at a time, well inside the horizon.

Not supported, on purpose: yearly rules, rules more complex than the list offers, turning an existing one-off meeting into a series (schedule a recurring one instead), and inviting a guest to one occurrence of a series alone (guests are invited to the series).
A monthly rule on the 29th to 31st skips months without that date, as RFC 5545 says and Google Calendar does.
