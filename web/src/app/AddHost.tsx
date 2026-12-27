import { useEffect, useState } from "react";

import { onAddRequest, type AddRequest } from "@/lib/searchEvents";

import { AddToLibrary } from "./work/AddToSolarr";

/** The add dialog a search opens; it lives outside the results, which close as the dialog takes the focus. */
export function AddHost() {
  const [request, setRequest] = useState<AddRequest>();
  useEffect(() => onAddRequest(setRequest), []);
  if (!request) return null;
  return <AddToLibrary candidate={request.candidate} categoryId={String(request.categoryId)} onDone={() => setRequest(undefined)} />;
}
