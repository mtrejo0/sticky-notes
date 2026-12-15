CREATE TABLE IF NOT EXISTS spaces (
    id         BIGSERIAL PRIMARY KEY,
    name       TEXT NOT NULL,
    kind       TEXT NOT NULL CHECK (kind IN ('personal', 'public')),
    owner_id   BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX IF NOT EXISTS spaces_one_personal_per_user
    ON spaces (owner_id)
    WHERE kind = 'personal';

CREATE INDEX IF NOT EXISTS spaces_kind_name_idx ON spaces (kind, lower(name));

-- Personal space for every existing account.
INSERT INTO spaces (name, kind, owner_id)
SELECT u.username || '''s space', 'personal', u.id
FROM users u
WHERE NOT EXISTS (
    SELECT 1 FROM spaces s WHERE s.owner_id = u.id AND s.kind = 'personal'
);

ALTER TABLE notes ADD COLUMN IF NOT EXISTS space_id BIGINT REFERENCES spaces(id) ON DELETE CASCADE;

UPDATE notes n
SET space_id = s.id
FROM spaces s
WHERE n.space_id IS NULL
  AND s.owner_id = n.user_id
  AND s.kind = 'personal';

DELETE FROM notes WHERE space_id IS NULL;

DO $$
BEGIN
  IF NOT EXISTS (
    SELECT 1 FROM pg_constraint WHERE conname = 'notes_space_id_fkey'
  ) THEN
    ALTER TABLE notes
      ADD CONSTRAINT notes_space_id_fkey
      FOREIGN KEY (space_id) REFERENCES spaces(id) ON DELETE CASCADE;
  END IF;
END $$;

ALTER TABLE notes ALTER COLUMN space_id SET NOT NULL;

CREATE INDEX IF NOT EXISTS notes_space_id_idx ON notes(space_id);
