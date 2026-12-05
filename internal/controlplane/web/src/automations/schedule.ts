// describeCron says a five-field cron expression in words, or returns null.
// It says only what it can say exactly, for the shapes people write most. The
// server (internal/triggers/cron.go) accepts far more than this, and for any of
// that the screen shows the expression alone: a wrong sentence is worse than
// none.

const weekdayNames = ["Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"];
const weekdayAliases: Record<string, number> = Object.fromEntries(weekdayNames.flatMap((name, index) => [[name.toLowerCase(), index], [name.slice(0, 3).toLowerCase(), index]]));

const pad = (value: number) => String(value).padStart(2, "0");

// number reads a plain decimal within [min, max], or undefined.
function number(text: string, min: number, max: number): number | undefined {
  if (!/^\d+$/.test(text)) return undefined;
  const value = Number(text);
  return value >= min && value <= max ? value : undefined;
}

// numbers reads a comma list of plain numbers without repeats, or null.
function numbers(text: string, min: number, max: number): number[] | null {
  const values = text.split(",").map(item => number(item, min, max));
  if (values.some(value => value === undefined)) return null;
  if (new Set(values).size !== values.length) return null;
  return values as number[];
}

// step reads "*/N" where N divides size, so the runs are evenly spaced all
// the way round, and returns N.
function step(text: string, size: number): number | undefined {
  const match = /^\*\/(\d+)$/.exec(text);
  if (!match) return undefined;
  const value = Number(match[1]);
  return value >= 1 && size % value === 0 ? value : undefined;
}

function weekdayValue(text: string): number | undefined {
  const name = text.toLowerCase();
  return Object.hasOwn(weekdayAliases, name) ? weekdayAliases[name] : number(text, 0, 7);
}

// weekdays reads a day-of-week field of numbers, names, ranges and lists into
// the sorted set of days 0 (Sunday) to 6, or null.
function weekdays(text: string): number[] | null {
  const days = new Set<number>();
  for (const item of text.split(",")) {
    const [from, to, extra] = item.split("-");
    if (extra !== undefined || item.includes("/")) return null;
    const start = weekdayValue(from);
    const end = to === undefined ? start : weekdayValue(to);
    if (start === undefined || end === undefined || end < start) return null;
    for (let day = start; day <= end; day++) days.add(day % 7);
  }
  return [...days].sort((a, b) => a - b);
}

const same = (days: number[], wanted: number[]) => days.length === wanted.length && days.every((day, index) => day === wanted[index]);

const list = (items: (string | number)[]) => (items.length < 2 ? items.join("") : `${items.slice(0, -1).join(", ")} and ${items.at(-1)}`);

function dayOfWeekPhrase(days: number[], at: string) {
  if (days.length === 7) return `Daily at ${at}`;
  if (same(days, [1, 2, 3, 4, 5])) return `Weekdays at ${at}`;
  if (same(days, [0, 6])) return `Weekends at ${at}`;
  return `On ${list(days.map(day => weekdayNames[day]))} at ${at}`;
}

function dayOfMonthPhrase(days: number[], at: string) {
  return days.length === 1 ? `On day ${days[0]} of the month at ${at}` : `On days ${list(days)} of the month at ${at}`;
}

// describeCron returns a sentence for the expression, or null when it is not
// one of the shapes below. The month is always `*`, and a day of the month and
// a day of the week never both appear, since cron reads those as either.
//   * * * * *            Every minute
//   */N * * * *          Every N minutes          (N divides 60)
//   M * * * *            Hourly at :MM
//   M */N * * *          Every N hours at :MM     (N divides 24)
//   M H * * *            Daily at HH:MM           (H may be a list)
//   M H * * 1-5          Weekdays at HH:MM, Weekends at HH:MM, or On Monday and Thursday at HH:MM
//   M H D * *            On day D of the month at HH:MM
export function describeCron(expression: string): string | null {
  const fields = expression.trim().split(/\s+/);
  if (fields.length !== 5) return null;
  const [minuteField, hourField, dayField, monthField, weekdayField] = fields;
  if (monthField !== "*") return null;

  const minute = number(minuteField, 0, 59);
  const everyDay = dayField === "*" && weekdayField === "*";
  if (everyDay && hourField === "*") {
    const minutes = minuteField === "*" ? 1 : step(minuteField, 60);
    if (minutes === 1) return "Every minute";
    if (minutes) return `Every ${minutes} minutes`;
    return minute === undefined ? null : `Hourly at :${pad(minute)}`;
  }
  if (minute === undefined) return null;

  if (everyDay) {
    const hours = step(hourField, 24);
    if (hours === 1) return `Hourly at :${pad(minute)}`;
    if (hours) return `Every ${hours} hours at :${pad(minute)}`;
  }
  const hours = numbers(hourField, 0, 23);
  if (!hours) return null;
  const at = list(hours.toSorted((a, b) => a - b).map(hour => `${pad(hour)}:${pad(minute)}`));

  if (everyDay) return `Daily at ${at}`;
  if (dayField === "*") {
    const days = weekdays(weekdayField);
    return days && dayOfWeekPhrase(days, at);
  }
  if (weekdayField === "*") {
    const days = numbers(dayField, 1, 31);
    return days && dayOfMonthPhrase(days.toSorted((a, b) => a - b), at);
  }
  return null;
}
