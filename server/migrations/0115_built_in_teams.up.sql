-- A built-in Team the workspace chose not to use. It stays installed.
ALTER TABLE field_pack ADD COLUMN turned_off boolean NOT NULL DEFAULT false,
  ADD CONSTRAINT field_pack_turned_off_check CHECK (NOT turned_off OR source = 'shipped');
