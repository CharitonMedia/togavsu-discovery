-- Published views for other modules under views:discovery.exhibits:read and
-- views:discovery.privilege_log:read.
CREATE VIEW exhibits AS
  SELECT
    a.file_id,
    a.matter_id,
    a.exhibit_number,
    COALESCE(p.status, 'unreviewed') AS producibility
  FROM exhibit_assignments a
  LEFT JOIN file_producibility p ON p.file_id = a.file_id
  WHERE a.cleared_at IS NULL;

CREATE VIEW privilege_log AS
  SELECT
    e.id AS entry_id,
    e.matter_id,
    e.file_id,
    e.description,
    e.basis,
    e.date_of_communication,
    e.authors,
    e.recipients,
    e.exhibit_number,
    e.question_id,
    e.set_id
  FROM privilege_entries e;
