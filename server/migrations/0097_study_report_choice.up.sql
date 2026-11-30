-- Whether a finished study writes its report. Existing and new studies do unless the creator opts out.
ALTER TABLE card ADD COLUMN report boolean NOT NULL DEFAULT true;
ALTER TABLE study_draft_request ADD COLUMN report boolean NOT NULL DEFAULT true;
