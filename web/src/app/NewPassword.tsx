import { t } from "@/lib/i18n";
import { useAuthPolicy } from "@/lib/useAuthPolicy";
export const MIN_PASSWORD_LENGTH = 8;

/** The rule new passwords follow here: the instance may have dropped the minimum length (Manage > Users). */
export function useAllowUnsafePasswords(): boolean {
  return useAuthPolicy().data?.allow_unsafe_passwords ?? false;
}

/** A new password is ready to send when it is long enough (or the instance allows any) and typed twice the same. */
export function passwordReady(password: string, repeat: string, allowUnsafe = false): boolean {
  const longEnough = allowUnsafe ? password !== "" : [...password].length >= MIN_PASSWORD_LENGTH;
  return longEnough && password === repeat;
}

/** Both new-password fields in one column, same width and spacing, with the rule below: a typo here would lock the person out of their own account. */
export function NewPassword({
  password,
  repeat,
  onPassword,
  onRepeat,
  inputClassName,
  passwordLabel = t("users.newPassword"),
}: {
  password: string;
  repeat: string;
  onPassword: (value: string) => void;
  onRepeat: (value: string) => void;
  inputClassName: string;
  passwordLabel?: string;
}) {
  const allowUnsafe = useAllowUnsafePasswords();
  const differs = repeat !== "" && repeat !== password;
  return (
    <div className="flex min-w-40 flex-1 flex-col gap-2">
      <label className="flex flex-col gap-1 text-xs text-ink-muted">
        {passwordLabel}
        <input
          className={inputClassName}
          type="password"
          value={password}
          autoComplete="new-password"
          onChange={(event) => onPassword(event.target.value)}
        />
      </label>
      <label className="flex flex-col gap-1 text-xs text-ink-muted">
        {t("password.repeat")}
        <input
          className={inputClassName}
          type="password"
          value={repeat}
          autoComplete="new-password"
          aria-invalid={differs}
          onChange={(event) => onRepeat(event.target.value)}
        />
      </label>
      <span className={differs ? "text-xs text-danger" : "text-xs text-ink-muted"}>
        {differs ? t("password.differ") : allowUnsafe ? t("password.anyLength") : t("password.minLength", { count: MIN_PASSWORD_LENGTH })}
      </span>
    </div>
  );
}
