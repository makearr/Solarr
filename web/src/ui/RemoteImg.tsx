import { useState } from "react";

import { remoteImage, type RemoteImageSize } from "@/lib/remoteImage";

/** A provider's picture from Solarr's cache; when it cannot be served, the fallback (an empty block by default) stands in, never a broken image. */
export function RemoteImg({ address, size, alt = "", className, fallback }: { address: string; size: RemoteImageSize; alt?: string; className?: string; fallback?: React.ReactNode }) {
  const [failed, setFailed] = useState<string>();
  if (failed === address) return <>{fallback ?? <span aria-hidden className={`block bg-surface ${className ?? ""}`} />}</>;
  return <img src={remoteImage(address, size)} alt={alt} loading="lazy" className={className} onError={() => setFailed(address)} />;
}
