// What the server answers for the Stats page of a busy server: working weeks, quiet weekends and nights, a slow
// Christmas and one release day that stands out.
const LAST_DAY = Date.UTC(2026, 11, 30); // a Wednesday
const DAY = 86_400_000;
const BEFORE = 92_484;

/** By weekday, from Sunday. */
const WEEK = [560, 1390, 1460, 1420, 1480, 1310, 590];
/** Small differences between the weeks, in percent. */
const DRIFT = [0, 4, -3, 6, -5, 2, 8, -2, 3, -6, 5];
const SPECIAL: Record<string, number> = {
  '2026-12-17': 2940, // the release
  '2026-12-24': 460,
  '2026-12-25': 290,
};
/** Messages by hour of the day, in relation to each other: quiet at night, a dip at lunch. */
const HOURS = [32, 24, 17, 13, 13, 21, 39, 86, 165, 259, 302, 292, 237, 266, 298, 288, 255, 201, 148, 137, 144, 130, 93, 57];

const sum = (values: number[]) => values.reduce((a, b) => a + b, 0);

export const PEAK_LABEL = 'Peak: Dec 17 · 2,940';

export function busyStats(days: number) {
  let total = BEFORE;
  const daily = Array.from({ length: days }, (_, i) => {
    const ago = days - 1 - i;
    const day = new Date(LAST_DAY - ago * DAY);
    const date = day.toISOString().slice(0, 10);
    const count = SPECIAL[date] ?? Math.round((WEEK[day.getUTCDay()]! * (100 + DRIFT[ago % DRIFT.length]!)) / 100);
    total += count;
    return { date, count, total };
  });
  const sent = total - BEFORE;
  const people = Math.round(sent * 0.095);
  const services = Math.round(sent * 0.025);
  const week = sum(daily.slice(-3).map((d) => d.count)); // since Monday
  return {
    days,
    time_zone: 'America/Edmonton',
    totals: {
      today: { count: daily.at(-1)!.count, previous: daily.at(-1)!.count - 86 },
      week: { count: week, previous: week - 212 },
      all_time: { count: total, previous: BEFORE },
    },
    daily,
    hourly: HOURS.map((h) => Math.round((h * sent) / sum(HOURS))),
    channels: ['lounge', 'releases', 'random'].map((name, i) => ({
      uuid: `stats-${i}`,
      name,
      count: Math.round(sent * [0.31, 0.18, 0.07][i]!),
    })),
    senders: { people, agents: sent - people - services, services },
  };
}
