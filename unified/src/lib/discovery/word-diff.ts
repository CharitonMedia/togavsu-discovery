/**
 * Word-level diff between two answer versions (LCS over whitespace-split words).
 * No diff library is installed; answers are short, so the O(n*m) table is fine.
 * ponytail: O(n*m) memory; swap for Myers diff if answers grow past a few thousand words.
 */
export type DiffSpan = { op: "same" | "ins" | "del"; text: string };

export function wordDiff(before: string, after: string): DiffSpan[] {
  const a = before.split(/\s+/).filter(Boolean);
  const b = after.split(/\s+/).filter(Boolean);
  const n = a.length;
  const m = b.length;
  // lcs[i][j] = LCS length of a[i..] and b[j..]
  const lcs = Array.from({ length: n + 1 }, () => new Array<number>(m + 1).fill(0));
  for (let i = n - 1; i >= 0; i--) {
    for (let j = m - 1; j >= 0; j--) {
      lcs[i][j] = a[i] === b[j] ? lcs[i + 1][j + 1] + 1 : Math.max(lcs[i + 1][j], lcs[i][j + 1]);
    }
  }
  const out: DiffSpan[] = [];
  const push = (op: DiffSpan["op"], word: string) => {
    const last = out[out.length - 1];
    if (last && last.op === op) last.text += " " + word;
    else out.push({ op, text: word });
  };
  let i = 0;
  let j = 0;
  while (i < n && j < m) {
    if (a[i] === b[j]) {
      push("same", a[i]);
      i++;
      j++;
    } else if (lcs[i + 1][j] >= lcs[i][j + 1]) {
      push("del", a[i++]);
    } else {
      push("ins", b[j++]);
    }
  }
  while (i < n) push("del", a[i++]);
  while (j < m) push("ins", b[j++]);
  return out;
}
