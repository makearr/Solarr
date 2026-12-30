import { Link } from "@tanstack/react-router";

/** A file's path as shown anywhere: a link to its item where it has one, text where it has none. */
export function ItemPath({ workId, path, className }: { workId?: number | null; path: string; className?: string }) {
  if (!workId) return <span className={className} title={path}>{path}</span>;
  return (
    <Link to="/works/$id" params={{ id: String(workId) }} title={path} className={`${className ?? ""} hover:text-accent hover:underline`} onClick={(event) => event.stopPropagation()}>
      {path}
    </Link>
  );
}
