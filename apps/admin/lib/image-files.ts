/** 画像ファイルの選択時の簡易検査（案内用。本当の検査・再エンコードはAPIが行う）。 */
export const ACCEPTED_IMAGE_TYPES = ["image/jpeg", "image/png", "image/webp"] as const;
export const ACCEPT_ATTR = ACCEPTED_IMAGE_TYPES.join(",");
export const MAX_IMAGE_BYTES = 10 * 1024 * 1024;

type FileLike = { name: string; type: string; size: number };

/** 1枚の検査。問題があれば利用者向けの文言を返す。 */
export function checkImageFile(f: FileLike): string | null {
  if (!(ACCEPTED_IMAGE_TYPES as readonly string[]).includes(f.type)) return `「${f.name}」は使えない形式です（JPEG・PNG・WebPのみ）。`;
  if (f.size > MAX_IMAGE_BYTES) return `「${f.name}」が大きすぎます（10MiBまで）。`;
  return null;
}

/**
 * 選ばれたファイルを、あと room 枚の空きに収まる範囲で採用する。
 * 使えないファイルは飛ばして理由を problems に積み、空きを超えた分は1つの文言にまとめる。
 */
export function selectImageFiles<T extends FileLike>(files: T[], room: number, max: number): { accepted: T[]; problems: string[] } {
  const accepted: T[] = [];
  const problems: string[] = [];
  let over = false;
  for (const f of files) {
    const p = checkImageFile(f);
    if (p) { problems.push(p); continue; }
    if (accepted.length >= room) { over = true; continue; }
    accepted.push(f);
  }
  if (over) problems.push(`写真は${max}枚までです。`);
  return { accepted, problems };
}
