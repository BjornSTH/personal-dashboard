CREATE TABLE IF NOT EXISTS profile (
 id INTEGER PRIMARY KEY CHECK(id=1), display_name TEXT NOT NULL DEFAULT '', birth_date TEXT NOT NULL,
 interests_json TEXT NOT NULL DEFAULT '[]', created_at TEXT NOT NULL, updated_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS habits (
 id INTEGER PRIMARY KEY AUTOINCREMENT, title TEXT NOT NULL CHECK(length(title) BETWEEN 1 AND 100),
 created_at TEXT NOT NULL, updated_at TEXT NOT NULL, archived_at TEXT
);
CREATE TABLE IF NOT EXISTS habit_completions (
 id INTEGER PRIMARY KEY AUTOINCREMENT, habit_id INTEGER NOT NULL REFERENCES habits(id),
 completion_date TEXT NOT NULL, completed_at TEXT NOT NULL, UNIQUE(habit_id, completion_date)
);
CREATE INDEX IF NOT EXISTS completion_date_idx ON habit_completions(completion_date);
CREATE TABLE IF NOT EXISTS news_sources (
 id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL, feed_url TEXT NOT NULL UNIQUE, enabled INTEGER NOT NULL DEFAULT 1 CHECK(enabled IN (0,1)), last_fetched_at TEXT, last_error TEXT
);
CREATE TABLE IF NOT EXISTS news_articles (
 id INTEGER PRIMARY KEY AUTOINCREMENT, source_id INTEGER NOT NULL REFERENCES news_sources(id), external_id TEXT NOT NULL,
 title TEXT NOT NULL, summary TEXT NOT NULL DEFAULT '', url TEXT NOT NULL, published_at TEXT,
 fetched_at TEXT NOT NULL, UNIQUE(source_id, external_id)
);
CREATE INDEX IF NOT EXISTS articles_published_idx ON news_articles(published_at);
CREATE TABLE IF NOT EXISTS news_feedback (
 article_id INTEGER PRIMARY KEY REFERENCES news_articles(id) ON DELETE CASCADE,
 value TEXT NOT NULL CHECK(value IN ('like','dislike')), updated_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS tarot_draws (
 id INTEGER PRIMARY KEY AUTOINCREMENT, selected_date TEXT NOT NULL UNIQUE, card_key TEXT NOT NULL, drawn_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS dice_rolls (
 id INTEGER PRIMARY KEY AUTOINCREMENT, selected_date TEXT NOT NULL, sides INTEGER NOT NULL CHECK(sides IN (4,6,8,10,12,20,100)),
 result INTEGER NOT NULL CHECK(result >= 1 AND result <= sides), rolled_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS dice_date_idx ON dice_rolls(selected_date, id DESC);
