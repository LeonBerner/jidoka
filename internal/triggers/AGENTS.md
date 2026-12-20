# internal/triggers

Cron schedules for automations.

## Owns

- `internal/triggers`: `ParseCron` and `Cron.Next`. It has no state and no I/O, and imports only
  the standard library. `internal/factory`, `internal/sources` and `internal/controlplane`
  call it.

## Invariants

- A schedule is exactly five fields in an IANA timezone. `ParseCron` refuses a newline, an
  environment assignment or `CRON_TZ` (`TestParseCronRejectsNonFiveFieldAndUnsafeForms`).
- `Next` steps through UTC minutes and matches them in the schedule's timezone. So a time that a
  DST gap skips never fires, and a repeated hour fires twice
  (`TestCronDSTGapDoesNotFireAndRepeatFiresTwice`).
- When both day of month and day of week are restricted, either one matches, as Vixie cron
  does (`TestCronUsesVixieDayOfMonthWeekdayOR`).
- `ParseCron` refuses a schedule with no possible occurrence, such as 30 February, so a parsed
  `Cron` always has a next time. Callers rely on that and do not check for the zero time.

## Tests

- `go test ./internal/triggers` (unit)
