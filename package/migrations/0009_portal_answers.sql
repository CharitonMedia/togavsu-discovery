-- Slice D (portal): the client side in the client portal.

-- Not applicable: the client's short reason. NULL means the request applies. The answer
-- check counts a request with a reason as answered, and the response export prints the
-- reason.
ALTER TABLE questions ADD COLUMN not_applicable_reason TEXT NULL;
ALTER TABLE answer_history ADD COLUMN not_applicable_reason TEXT NULL;

-- Every document a client sent for a request, with when it came in, so the client and
-- the firm see what was already sent and nothing goes twice.
CREATE TABLE client_uploads (
  file_id TEXT PRIMARY KEY REFERENCES core.files (id) ON DELETE RESTRICT,
  set_id TEXT NOT NULL REFERENCES sets (id) ON DELETE CASCADE,
  question_id TEXT NOT NULL REFERENCES questions (id) ON DELETE CASCADE,
  name TEXT NOT NULL DEFAULT '',
  supplement BOOLEAN NOT NULL DEFAULT false,
  uploaded_by TEXT NOT NULL DEFAULT '',
  uploaded_at TIMESTAMPTZ NOT NULL
);

CREATE INDEX client_uploads_set_idx ON client_uploads (set_id, question_id, uploaded_at);

-- Ask your attorney: a client's question about one request, the firm's reply, and when
-- staff marked it done.
CREATE TABLE client_questions (
  id TEXT PRIMARY KEY,
  set_id TEXT NOT NULL REFERENCES sets (id) ON DELETE CASCADE,
  question_id TEXT NOT NULL REFERENCES questions (id) ON DELETE NO ACTION,
  matter_id TEXT NOT NULL REFERENCES core.matters (id) ON DELETE RESTRICT,
  client_text TEXT NOT NULL,
  asked_by TEXT NOT NULL DEFAULT '',
  created_at TIMESTAMPTZ NOT NULL,
  reply_text TEXT NULL,
  replied_by TEXT NULL REFERENCES core.users (id) ON DELETE RESTRICT,
  replied_at TIMESTAMPTZ NULL,
  done_by TEXT NULL REFERENCES core.users (id) ON DELETE RESTRICT,
  done_at TIMESTAMPTZ NULL
);

CREATE INDEX client_questions_open_idx ON client_questions (matter_id, created_at) WHERE done_at IS NULL;
CREATE INDEX client_questions_set_idx ON client_questions (set_id, question_id, created_at);
