// Settings asks for edit mode on its way to the dashboard; a flag, so no address carries it.
let asked = false;

export function askToCustomize(): void {
  asked = true;
}

export const customizeAsked = (): boolean => asked;

export function customizeHandled(): void {
  asked = false;
}
