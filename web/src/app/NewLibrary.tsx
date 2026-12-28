import { useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Plus } from "lucide-react";
import { t } from "@/lib/i18n";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { mediaTypeName } from "@/lib/mediaTypeIcon";
import { problemText } from "@/lib/useNotifications";
import { useMediaTypes } from "@/lib/useMediaTypes";
import { Button } from "@/ui/Button";
import { inputStyle, labelStyle, addFormStyle } from "@/ui/form";

import { KindSelect } from "./LibraryKindSelect";
import { TargetChoiceField, useTargetChoice } from "./LibraryTargetChoice";

type MediaType = components["schemas"]["MediaType"];
type Category = components["schemas"]["LibraryCategory"];

/** A library about to be created: the first type this build brings until one is picked, named after its type until
 *  someone types a name (2026-09-19: "the default library name should always be the category, for example Music"). */
export function useNewLibrary() {
  const mediaTypes = useMediaTypes();
  const [picked, setPicked] = useState<MediaType>();
  const [typedName, setName] = useState<string>();
  const [kind, setKind] = useState("");
  const mediaType = picked ?? mediaTypes[0]?.key;
  const typeName = mediaType ? mediaTypeName(mediaType) : "";
  const kinds = mediaTypes.find((type) => type.key === mediaType)?.kinds ?? [];
  const effectiveKind = kind || kinds[0]?.key || "";
  // A kind of adult content is added only after the person confirms it.
  const adultKind = kinds.find((candidate) => candidate.key === effectiveKind)?.adult === true;
  const [adultConfirmed, setAdultConfirmed] = useState(false);
  // Anime is one library for its series and its films, so movies start ticked for it unless unticked.
  const [asked, setAsked] = useState<Record<string, boolean>>({});
  const offeredTypes = mediaTypes.filter((type) => type.key !== mediaType);
  const isAlso = (key: string) => asked[key] ?? (key === "movie" && mediaType === "tv" && effectiveKind === "anime");
  const alsoTypes = offeredTypes.filter((type) => isAlso(type.key)).map((type) => type.key);
  const target = useTargetChoice(mediaType);
  // What an earlier try already made: another try goes on from there instead of creating a second library.
  const [made, setMade] = useState<{ library: Category; types: string[] }>();
  return {
    offeredTypes,
    alsoTypes,
    target,
    toggleAlso: (key: string, on: boolean) => setAsked((current) => ({ ...current, [key]: on })),
    mediaTypes,
    mediaType,
    typeName,
    name: typedName ?? typeName,
    kind,
    adultKind,
    adultConfirmed,
    unconfirmed: adultKind && !adultConfirmed,
    setAdultConfirmed,
    setName: (value: string) => {
      setMade(undefined);
      setName(value);
    },
    setKind: (value: string) => {
      setMade(undefined);
      setKind(value);
    },
    setMediaType: (value: MediaType) => {
      setMade(undefined);
      setPicked(value);
      setKind("");
      setAsked({});
    },
    reset: () => {
      setMade(undefined);
      setName(undefined);
    },
    create: async () => {
      if (!mediaType) throw new Error("no media type to create a library of");
      const name = (typedName ?? typeName).trim() || typeName;
      const library = made?.library ?? (await ok(api.POST("/categories", { body: { name, media_type: mediaType, kind: kind || undefined } })));
      const types = [...(made?.types ?? [])];
      setMade({ library, types });
      try {
        for (const key of alsoTypes.filter((also) => !types.includes(also))) {
          await ok(api.POST("/categories/{id}/types", { params: { path: { id: library.id } }, body: { media_type: key as MediaType } }));
          types.push(key);
        }
        await target.apply(library.id);
      } catch (error) {
        throw new Error(t("newLibrary.addedWithout", { detail: problemText(error) }), { cause: error });
      }
      return library;
    },
  };
}

export type NewLibrary = ReturnType<typeof useNewLibrary>;

/** The name, media type and kind of a library about to be created, as one row of inline fields. */
export function NewLibraryFields({ library }: { library: NewLibrary }) {
  return (
    <>
      <label className={`${labelStyle} min-w-32 flex-1`}>
        {t("setup.library.name")}
        <input
          className={inputStyle}
          value={library.name}
          placeholder={library.typeName}
          autoComplete="off"
          onChange={(event) => library.setName(event.target.value)}
        />
      </label>
      <label className={labelStyle}>
        {t("libraryFolders.type")}
        <select
          className={inputStyle}
          value={library.mediaType ?? ""}
          onChange={(event) => library.setMediaType(event.target.value as MediaType)}
        >
          {library.mediaTypes.map((type) => (
            <option key={type.key} value={type.key}>
              {type.label}
            </option>
          ))}
        </select>
      </label>
      {library.mediaType && <KindSelect mediaType={library.mediaType} value={library.kind} onChange={library.setKind} />}
      {library.adultKind && (
        <label className="flex items-center gap-1 text-sm">
          <input type="checkbox" checked={library.adultConfirmed} onChange={(event) => library.setAdultConfirmed(event.target.checked)} />
          {t("newLibrary.holdsAdultContent")}
        </label>
      )}
      <TargetChoiceField choice={library.target} />
      {library.offeredTypes.length > 0 && (
        <fieldset className="flex flex-wrap items-center gap-x-3 gap-y-1 text-sm">
          <legend className="sr-only">{t("categories.alsoHolds")}</legend>
          <span className="text-ink-muted">{t("categories.alsoHolds")}</span>
          {library.offeredTypes.map((type) => (
            <label key={type.key} className="flex items-center gap-1">
              <input
                type="checkbox"
                checked={library.alsoTypes.includes(type.key)}
                onChange={(event) => library.toggleAlso(type.key, event.target.checked)}
              />
              {type.label}
            </label>
          ))}
        </fieldset>
      )}
    </>
  );
}

/** The form a library is added with, on the Libraries page and in the category settings. */
export function AddLibraryForm({ onAdded }: { onAdded?: () => void } = {}) {
  const queryClient = useQueryClient();
  const library = useNewLibrary();
  const create = useMutation({
    meta: { handlesErrors: true },
    mutationFn: library.create,
    onSuccess: () => {
      library.reset();
      onAdded?.();
    },
    // Also after a failure: the library may be there without all that was chosen for it.
    onSettled: () => {
      void queryClient.invalidateQueries({ queryKey: ["libraries"] });
      void queryClient.invalidateQueries({ queryKey: ["categories"] });
    },
  });

  return (
    <form
      className={addFormStyle}
      onSubmit={(event) => {
        event.preventDefault();
        create.mutate();
      }}
    >
      <NewLibraryFields library={library} />
      <Button variant="primary" type="submit" disabled={create.isPending || !library.mediaType || library.unconfirmed}>
        <Plus aria-hidden className="size-4" />
        {create.isPending ? t("addDialog.adding") : t("nav.addLibrary")}
      </Button>
      {create.isError && <p className="w-full text-xs text-danger">{problemText(create.error)}</p>}
    </form>
  );
}
