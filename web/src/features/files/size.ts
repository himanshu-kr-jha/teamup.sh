/**
 * A size as a person reads it: "820 KB", "1.5 MB", "16 MB". A whole number of
 * megabytes is written without a ".0", as the server writes it in a refusal.
 */
export function humanSize(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${Math.round(bytes / 1024)} KB`;
  return `${(bytes / 1024 / 1024).toFixed(1).replace(/\.0$/, '')} MB`;
}
