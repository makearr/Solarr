/** Two spellings of one folder: a slash at the end says nothing. */
export function samePath(one: string, other: string): boolean {
  return one.trim().replace(/\/+$/, "") === other.trim().replace(/\/+$/, "");
}
