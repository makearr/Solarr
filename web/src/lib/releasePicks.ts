// The first tier of release groups TRaSH Guides names per kind of release (MIT, see ATTRIBUTION.md), films from its
// Radarr lists and series from its Sonarr lists.
export const GROUP_PICKS: Record<string, Partial<Record<"hd_bluray" | "web" | "uhd_bluray" | "remux", string[]>>> = {
  "movie": {
    "hd_bluray": [
      "ATELiER",
      "BBQ",
      "BMF",
      "c0kE",
      "Chotab",
      "CRiSC",
      "CtrlHD",
      "D-Z0N3",
      "Dariush",
      "decibeL",
      "DON",
      "EbP",
      "EDPH",
      "Geek",
      "LolHD",
      "NCmt",
      "PTer",
      "TayTO",
      "TDD",
      "TnP",
      "VietHD",
      "ZQ",
      "ZoroSenpai"
    ],
    "web": [
      "ABBIE",
      "AJP69",
      "APEX",
      "BLUTONiUM",
      "BYNDR",
      "CMRG",
      "CRFW",
      "CRUD",
      "FLUX",
      "GNOME",
      "HONE",
      "KiNGS",
      "Kitsune",
      "MADSKY",
      "NOSiViD",
      "NTb",
      "NTG",
      "RAWR",
      "SiC",
      "TEPES",
      "TheFarm",
      "ZoroSenpai"
    ],
    "uhd_bluray": [
      "ATELiER",
      "CtrlHD",
      "MainFrame",
      "DON",
      "W4NK3R"
    ],
    "remux": [
      "3L",
      "ATELiER",
      "BiZKiT",
      "BLURANiUM",
      "BMF",
      "CiNEPHiLES",
      "FraMeSToR",
      "PiRAMiDHEAD",
      "PmP",
      "WiLDCAT",
      "ZQ"
    ]
  },
  "tv": {
    "hd_bluray": [
      "Chotab",
      "CtrlHD",
      "DON",
      "EbP",
      "NTb",
      "PTer"
    ],
    "web": [
      "ABBiE",
      "AJP69",
      "APEX",
      "CasStudio",
      "CRFW",
      "CtrlHD",
      "FLUX",
      "HONE",
      "KiNGS",
      "Kitsune",
      "MADSKY",
      "monkee",
      "NOSiViD",
      "NTb",
      "NTG",
      "QOQ",
      "RAWR",
      "RTN",
      "SiC",
      "T6D",
      "TOMMY",
      "ViSUM"
    ],
    "remux": [
      "BLURANiUM",
      "BMF",
      "FraMeSToR",
      "PmP"
    ]
  }
};
