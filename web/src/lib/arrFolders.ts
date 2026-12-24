import { api, ok } from "@/api/client";

/** Adds an *Arr's folders to a library and answers what could not be done, one line a folder. */
export async function addArrFolders(paths: readonly string[], libraryId: number, readOnly: boolean): Promise<string[]> {
  const problems: string[] = [];
  let known: { id: number; path: string }[] | undefined;
  for (const path of paths) {
    const added = await api.POST("/rootfolders", { body: { path, read_only: readOnly } });
    let rootId = added.response.ok ? added.data?.id : undefined;
    // A folder already added (the usual case on a second import) is attached as it is.
    if (rootId === undefined) {
      known ??= await ok(api.GET("/rootfolders"));
      rootId = known.find((existing) => existing.path === path)?.id;
    }
    if (rootId === undefined) {
      problems.push(`${path}: ${(added.error as { detail?: string } | undefined)?.detail ?? "could not be used here"}`);
      continue;
    }
    const attached = await api.POST("/categories/{id}/rootfolders", { params: { path: { id: libraryId } }, body: { root_folder_id: rootId } });
    // A proxy's empty 502 parses to an error of "", so the status decides; a conflict is the state wanted.
    if (!attached.response.ok && attached.response.status !== 409) problems.push(`${path}: added, but not to the library`);
  }
  return problems;
}
