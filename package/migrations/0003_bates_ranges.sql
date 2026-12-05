-- Inclusive Bates number ranges from pdfcraft-cli doc_bates_multi.
ALTER TABLE production_items
  ADD COLUMN bates_first INTEGER,
  ADD COLUMN bates_last INTEGER;
