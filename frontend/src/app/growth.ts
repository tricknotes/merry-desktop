// Finds memory that keeps growing (F-45).

export const EVERY = 5000;
/** Without a sample for this long, a line breaks. */
export const GAP = 4 * EVERY;
export const MB = 1e6;

export interface Sample {
  time: number;
  cpu: number;
  memory: number;
}

const median = (values: number[]): number => [...values].sort((a, b) => a - b)[Math.floor(values.length / 2)];

/**
 * How much the memory grew, if it keeps growing: over at least five minutes
 * without a gap, each quarter is above the one before, by a fifth and 20 MB in
 * all. A program that has just started and settles does not count.
 */
export function growth(samples: Sample[]): { by: number; minutes: number } | null {
  let from = samples.length - 1;
  while (from > 0 && samples[from].time - samples[from - 1].time < GAP) from--;
  const run = samples.slice(Math.max(0, from));
  if (run.length < 20) return null;
  const minutes = (run.at(-1)!.time - run[0].time) / 60000;
  if (minutes < 5) return null;
  const quarter = Math.floor(run.length / 4);
  const m = [0, 1, 2, 3].map((i) => median(run.slice(i * quarter, i === 3 ? undefined : (i + 1) * quarter).map((s) => s.memory)));
  const by = m[3] - m[0];
  const last = m[3] - m[2];
  if (!(m[0] < m[1] && m[1] < m[2] && m[2] < m[3]) || by < 20 * MB || by < m[0] / 5 || last < by / 10) return null;
  return { by, minutes: Math.round(minutes) };
}
