import { t } from "@/lib/i18n";
import { Chip } from "@/ui/Chip";

/** A release MusicBrainz does not list: it came from Deezer and joins the MusicBrainz one once that appears. */
export function CatalogueBadge() {
  return (
    <Chip tone="caution" title={t("workPage.notOnMusicBrainzHint")}>
      {t("workPage.notOnMusicBrainz")}
    </Chip>
  );
}
