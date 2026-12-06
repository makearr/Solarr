-- IMDb's daily ratings dataset (metadata-providers: IMDb datasets); disposable like the rest of metadata.db.
CREATE TABLE imdb_rating (
  tconst TEXT    NOT NULL PRIMARY KEY,
  rating REAL    NOT NULL,
  votes  INTEGER NOT NULL
) WITHOUT ROWID;
