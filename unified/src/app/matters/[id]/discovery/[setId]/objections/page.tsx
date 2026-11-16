import { redirect } from "next/navigation";

// Retired (ROGs/RFP Stage 4): objections live in the per-question review panel
// on the set page. Old links land there.
export default async function Page({ params }: { params: Promise<{ id: string; setId: string }> }) {
  const { id, setId } = await params;
  redirect(`/matters/${id}/discovery/${setId}`);
}
