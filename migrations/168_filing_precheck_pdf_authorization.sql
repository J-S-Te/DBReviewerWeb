-- 旧批次不继承 PDF 原件或 OCR 权限。仅使用解析服务时不授予文本模型权限。
ALTER TABLE filing_prechecks
    ADD COLUMN IF NOT EXISTS pdf_authorized_by text,
    ADD COLUMN IF NOT EXISTS pdf_authorized_at timestamptz,
    ADD COLUMN IF NOT EXISTS ocr_authorized boolean NOT NULL DEFAULT false
        CHECK (NOT ocr_authorized OR COALESCE(pdf_authorized_by, '') <> '');

ALTER TABLE filing_precheck_history
    ADD COLUMN IF NOT EXISTS pdf_authorized_by text,
    ADD COLUMN IF NOT EXISTS pdf_authorized_at timestamptz,
    ADD COLUMN IF NOT EXISTS ocr_authorized boolean NOT NULL DEFAULT false
        CHECK (NOT ocr_authorized OR COALESCE(pdf_authorized_by, '') <> '');
