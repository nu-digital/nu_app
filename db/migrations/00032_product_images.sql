-- +goose Up
-- 購入申請・デジタルアセットの商品画像（出典つき）。docs/design/phase3-accounting.md §24。前進のみ。
-- 画像の原本は media_assets（既存の画像処理を通した、VPSの永続領域のコピー）。出典のページと利用条件の扱いを記録し、後から人が差し替え・削除できる。
ALTER TABLE expense_requests ADD COLUMN image_media_id uuid REFERENCES media_assets (id) ON DELETE RESTRICT;
ALTER TABLE expense_requests ADD COLUMN image_source_url text;
ALTER TABLE expense_requests ADD COLUMN image_note text;
ALTER TABLE expense_requests ADD CONSTRAINT expense_requests_image_text_valid CHECK (char_length(COALESCE(image_source_url, '')) <= 2000 AND char_length(COALESCE(image_note, '')) <= 500);
ALTER TABLE digital_assets ADD COLUMN image_media_id uuid REFERENCES media_assets (id) ON DELETE RESTRICT;
ALTER TABLE digital_assets ADD COLUMN image_source_url text;
ALTER TABLE digital_assets ADD COLUMN image_note text;
ALTER TABLE digital_assets ADD CONSTRAINT digital_assets_image_text_valid CHECK (char_length(COALESCE(image_source_url, '')) <= 2000 AND char_length(COALESCE(image_note, '')) <= 500);
-- 商品情報の補完の出所（identified＝確認できた／provisional＝暫定／NULL＝未補完）。後から人が確認・修正する
ALTER TABLE expense_requests ADD COLUMN enrichment_status text;
ALTER TABLE expense_requests ADD CONSTRAINT expense_requests_enrichment_valid CHECK (enrichment_status IS NULL OR enrichment_status IN ('identified', 'provisional'));
ALTER TABLE digital_assets ADD COLUMN enrichment_status text;
ALTER TABLE digital_assets ADD CONSTRAINT digital_assets_enrichment_valid CHECK (enrichment_status IS NULL OR enrichment_status IN ('identified', 'provisional'));

-- +goose Down
ALTER TABLE digital_assets DROP CONSTRAINT digital_assets_enrichment_valid;
ALTER TABLE digital_assets DROP COLUMN enrichment_status;
ALTER TABLE expense_requests DROP CONSTRAINT expense_requests_enrichment_valid;
ALTER TABLE expense_requests DROP COLUMN enrichment_status;
ALTER TABLE digital_assets DROP CONSTRAINT digital_assets_image_text_valid;
ALTER TABLE digital_assets DROP COLUMN image_note;
ALTER TABLE digital_assets DROP COLUMN image_source_url;
ALTER TABLE digital_assets DROP COLUMN image_media_id;
ALTER TABLE expense_requests DROP CONSTRAINT expense_requests_image_text_valid;
ALTER TABLE expense_requests DROP COLUMN image_note;
ALTER TABLE expense_requests DROP COLUMN image_source_url;
ALTER TABLE expense_requests DROP COLUMN image_media_id;
