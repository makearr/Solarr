import { useState } from "react";

import { t } from "@/lib/i18n";

/** Whether an app is signed in to with a user name and password rather than an API key. */
export const signsIn = (app: string) => app === "comicarr";

/** The sign-in fields of such an app; the two are kept as one secret, "user:password". */
export function SignInFields({ onChange, className, labelClassName }: { onChange: (secret: string) => void; className: string; labelClassName: string }) {
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const change = (nextUsername: string, nextPassword: string) => {
    setUsername(nextUsername);
    setPassword(nextPassword);
    onChange(nextUsername.trim() && nextPassword ? `${nextUsername.trim()}:${nextPassword}` : "");
  };
  return (
    <>
      <label className={labelClassName}>
        {t("arrImport.username")}
        <input className={className} value={username} autoComplete="off" onChange={(event) => change(event.target.value, password)} />
      </label>
      <label className={labelClassName}>
        {t("arrImport.password")}
        <input className={className} type="password" value={password} autoComplete="off" onChange={(event) => change(username, event.target.value)} />
      </label>
    </>
  );
}
