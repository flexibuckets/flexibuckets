export function previewKind(type: string, name: string) {
  const ext = name.split(".").pop()?.toLowerCase();
  if (/^image\/(jpeg|png|webp|gif|bmp|heic)$/.test(type) || /\.(jpg|jpeg|png|gif|heic|webp|bmp)$/i.test(name)) return "image";
  if (type.startsWith("video/") || /\.(mp4|mkv|mov|webm)$/i.test(name)) return "video";
  if (type.startsWith("audio/") || /\.(aac|mp3|wav|flac|m4a)$/i.test(name)) return "audio";
  if (type === "application/pdf" || ext === "pdf") return "pdf";
  if (type.startsWith("text/") || /\.(txt|csv|log|json|md|xml|js|ts|py|java|css|html)$/i.test(name)) return "text";
  return "other";
}
