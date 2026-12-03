/** Hands a downloaded body to the browser as a file: the link joins the page for the click (some browsers ignore a detached one) and the address outlives it. */
export function saveDownload(blob: Blob, fileName: string): void {
  const link = document.createElement("a");
  link.href = URL.createObjectURL(blob);
  link.download = fileName;
  link.hidden = true;
  document.body.appendChild(link);
  link.click();
  link.remove();
  // A download that has not started reading the address yet would fail if it were revoked in the same turn.
  setTimeout(() => URL.revokeObjectURL(link.href), 10_000);
}
