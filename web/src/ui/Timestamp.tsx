import { relativeTime } from "@/app/work/workFormat";

/** A server time as "3 hours ago" with the full local date on hover; never the raw ISO text. */
export function Timestamp({ value }: { value: string }) {
  const at = Date.parse(value);
  if (Number.isNaN(at)) return null;
  return (
    <time dateTime={value} title={new Date(at).toLocaleString()}>
      {relativeTime(at / 1000)}
    </time>
  );
}
