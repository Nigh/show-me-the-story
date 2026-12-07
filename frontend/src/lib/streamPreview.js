export function streamingPreviewText(content) {
  return (content || '').split(/\n+/).filter(paragraph => paragraph.trim()).slice(-3).join('\n\n');
}
