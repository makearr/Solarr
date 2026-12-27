import type { AddSubject } from "@/app/work/AddToSolarr";

const FOCUS = "solarr:search-focus";
const ADD = "solarr:search-add";

export interface AddRequest {
  readonly candidate: AddSubject;
  readonly categoryId: number;
}

/** Puts the cursor in the page's search box, narrowed to one library; false when the page has none. */
export function focusSearch(libraryId?: number): boolean {
  return !window.dispatchEvent(new CustomEvent(FOCUS, { detail: libraryId, cancelable: true }));
}

export function onSearchFocus(run: (libraryId: number | undefined) => void): () => void {
  const listen = (event: Event) => {
    event.preventDefault();
    run((event as CustomEvent<number | undefined>).detail);
  };
  window.addEventListener(FOCUS, listen);
  return () => window.removeEventListener(FOCUS, listen);
}

/** Opens the add dialog for something a search found, wherever the search was. */
export function requestAdd(request: AddRequest): void {
  window.dispatchEvent(new CustomEvent(ADD, { detail: request }));
}

export function onAddRequest(run: (request: AddRequest) => void): () => void {
  const listen = (event: Event) => run((event as CustomEvent<AddRequest>).detail);
  window.addEventListener(ADD, listen);
  return () => window.removeEventListener(ADD, listen);
}
