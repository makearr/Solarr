import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { api, ok } from "@/api/client";
import { t } from "@/lib/i18n";
import { Failed } from "@/ui/Failed";

import { Card } from "./SettingsCard";

const KEY = "search.fuzzy";

/** The loose second reading, switched per library; a library whose type has none shows no row. */
export function FuzzySearchCard({ libraries }: { libraries: readonly { category_id: number; name: string }[] }) {
  return (
    <Card wide title={t("librarySetting.search.fuzzy.name")} help={t("librarySetting.search.fuzzy.help")}>
      {libraries.map((library) => (
        <LibrarySwitch key={library.category_id} id={library.category_id} name={library.name} />
      ))}
    </Card>
  );
}

function LibrarySwitch({ id, name }: { id: number; name: string }) {
  const queryClient = useQueryClient();
  const settings = useQuery({
    queryKey: ["librarySettings", id],
    queryFn: () => ok(api.GET("/libraries/{id}/settings", { params: { path: { id } } })),
  });
  const save = useMutation({
    meta: { handlesErrors: true },
    mutationFn: (on: boolean) => ok(api.PATCH("/libraries/{id}/settings", { params: { path: { id } }, body: { values: { [KEY]: on } } })),
    onSuccess: (data) => queryClient.setQueryData(["librarySettings", id], data),
  });
  const setting = settings.data?.settings.find((one) => one.key === KEY);
  if (!setting) return null;
  return (
    <div>
      <label className="flex items-center gap-2 text-sm">
        <input type="checkbox" checked={setting.value === true} disabled={save.isPending} onChange={(event) => save.mutate(event.target.checked)} />
        {name}
      </label>
      {save.isError && <Failed error={save.error} className="text-xs text-danger">{t("importLists.refused")}</Failed>}
    </div>
  );
}
