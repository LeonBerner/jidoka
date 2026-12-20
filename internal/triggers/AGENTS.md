# internal/triggers

Cron schedules for automations.

## Owns

- `internal/triggers`: `ParseCron` and `Cron.Next`. The package has no state and no I/O, and it
  imports only the standard library. `internal/factory`, `internal/sources` and
  `internal/controlplane` call it.

## Invariants

- **Five fields.** A schedule is exactly five fields in an IANA timezone. `ParseCron` refuses a
  newline, an environment assignment or `CRON_TZ`. The timezone then comes only from the
  timezone that the automation names (`TestParseCronRejectsNonFiveFieldAndUnsafeForms`).
- **Daylight saving.** `Next` steps through UTC minutes and matches them in the schedule's
  timezone. A time that a DST gap skips then never fires, and a repeated hour fires twice
  (`TestCronDSTGapDoesNotFireAndRepeatFiresTwice`).
- **Day of month or day of week.** When a schedule restricts both, either one matches, as Vixie
  cron does (`TestCronUsesVixieDayOfMonthWeekdayOR`).
- **Always a next time.** `ParseCron` refuses a schedule with no possible occurrence, such as
  30 February. A parsed `Cron` then always has a next time. Callers rely on this and do not
  check for the zero time.

## Tests

- `go test ./internal/triggers` (unit)
