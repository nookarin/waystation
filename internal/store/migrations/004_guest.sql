-- Demo access: a guest is a throwaway user created by the "Try the demo" button.
-- It has no password (password_hash is never a valid hash), is never an admin and
-- is deleted, with its files, when its session ends.
ALTER TABLE users ADD COLUMN guest INTEGER NOT NULL DEFAULT 0;
