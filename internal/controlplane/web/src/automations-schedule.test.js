import assert from "node:assert/strict";
import test from "node:test";
import { testVite } from "./test-vite.js";

// schedule.ts is TypeScript, so it loads through Vite.
const { describeCron } = await (await testVite()).ssrLoadModule("/src/automations/schedule.ts");

// Each row is an expression and the sentence it must say.
const said = [
  ["* * * * *", "Every minute"],
  ["*/1 * * * *", "Every minute"],
  ["*/5 * * * *", "Every 5 minutes"],
  ["*/15 * * * *", "Every 15 minutes"],
  ["*/30 * * * *", "Every 30 minutes"],
  ["0 * * * *", "Hourly at :00"],
  ["15 * * * *", "Hourly at :15"],
  ["30 */1 * * *", "Hourly at :30"],
  ["0 */2 * * *", "Every 2 hours at :00"],
  ["45 */6 * * *", "Every 6 hours at :45"],
  ["30 2 * * *", "Daily at 02:30"],
  ["0 0 * * *", "Daily at 00:00"],
  ["0 9 * * 0-6", "Daily at 09:00"],
  ["0 17,9 * * *", "Daily at 09:00 and 17:00"],
  ["0 9 * * 1-7", "Daily at 09:00"],
  ["5 14 * * *", "Daily at 14:05"],
  ["  0   9  * * *  ", "Daily at 09:00"],
  ["0 9,17 * * *", "Daily at 09:00 and 17:00"],
  ["0 6,12,18 * * *", "Daily at 06:00, 12:00 and 18:00"],
  ["0 9 * * 1-5", "Weekdays at 09:00"],
  ["0 9 * * mon-fri", "Weekdays at 09:00"],
  ["0 9 * * MON,TUE,WED,THU,FRI", "Weekdays at 09:00"],
  ["0 9 * * 1,2,3,4,5", "Weekdays at 09:00"],
  ["0 10 * * 0,6", "Weekends at 10:00"],
  ["0 10 * * sat,sun", "Weekends at 10:00"],
  ["0 10 * * 6,7", "Weekends at 10:00"],
  ["0 9 * * 1", "On Monday at 09:00"],
  ["0 9 * * monday", "On Monday at 09:00"],
  ["0 9 * * 7", "On Sunday at 09:00"],
  ["0 9 * * 1,4", "On Monday and Thursday at 09:00"],
  ["0 9 * * 1,3,5", "On Monday, Wednesday and Friday at 09:00"],
  ["0 9 * * 1-3", "On Monday, Tuesday and Wednesday at 09:00"],
  ["0 8 1 * *", "On day 1 of the month at 08:00"],
  ["0 0 15 * *", "On day 15 of the month at 00:00"],
  ["0 8 1,15 * *", "On days 1 and 15 of the month at 08:00"],
  ["0 8 15,1 * *", "On days 1 and 15 of the month at 08:00"],
];

for (const [expression, sentence] of said) {
  test(`${expression} reads ${sentence}`, () => assert.equal(describeCron(expression), sentence));
}

// Each of these is valid cron, or close to it, that the words could not say
// exactly. The screen shows the expression alone.
const unsaid = [
  ["a month", "0 9 1 6 *"],
  ["a month name", "0 9 * jun *"],
  ["both a day of the month and a day of the week", "0 9 1 * 1"],
  ["a minute list", "0,30 * * * *"],
  ["a minute range", "0-10 * * * *"],
  ["a minute step that does not divide the hour", "*/7 * * * *"],
  ["a stepped range", "0-30/10 * * * *"],
  ["an hour range", "0 9-17 * * 1-5"],
  ["an hour step that does not divide the day", "0 */5 * * *"],
  ["a stepped weekday", "0 9 * * 1-5/2"],
  ["a stepped day of the month", "0 9 */2 * *"],
  ["a repeated hour", "0 9,9 * * *"],
  ["a repeated day of the month", "0 9 1,1 * *"],
  ["a minute past the hour", "60 * * * *"],
  ["an hour past the day", "0 24 * * *"],
  ["a day of the month past the month", "0 9 32 * *"],
  ["a day of the month of 0", "0 9 0 * *"],
  ["a day of the week of 8", "0 9 * * 8"],
  ["a backwards weekday range", "0 9 * * 5-1"],
  ["an unknown weekday name", "0 9 * * funday"],
  ["a weekday that names an object key", "0 9 * * constructor"],
  ["a weekday that names the prototype", "0 9 * * __proto__"],
  ["a minute of a star hour", "5 * * * 1"],
  ["a macro", "@daily"],
  ["four fields", "0 9 * *"],
  ["six fields", "0 0 9 * * *"],
  ["an empty string", ""],
];

for (const [reason, expression] of unsaid) {
  test(`says nothing for ${reason}`, () => assert.equal(describeCron(expression), null));
}
