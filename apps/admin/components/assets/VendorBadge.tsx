import { vendorBrand } from "@/lib/assets";

/** 購入元（Unity Asset Store・BOOTH・Adobeなど）を、色つきの札で視覚的に示す。色だけに頼らず、名前の文字も出す。 */
export default function VendorBadge({ vendor, url }: { vendor: string; url?: string }) {
  const b = vendorBrand(vendor, url);
  if (!b) return null;
  return (
    <span className="vendor-badge" data-vendor={b.key} style={{ ["--vendor-color" as string]: b.color }} title={`購入元: ${b.label}`}>
      <span className="vendor-dot" aria-hidden="true" />
      {b.label}
    </span>
  );
}
