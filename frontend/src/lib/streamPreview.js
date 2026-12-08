const PREVIEW_PARAGRAPHS = 7;

// Keep trailing separators intact so the next SSE chunk joins the same paragraph.
export function streamingPreviewTail(content) {
  const paragraphs = Array.from(content.matchAll(/[^\n]+/g)).filter(match => match[0].trim());
  const start = paragraphs.at(-PREVIEW_PARAGRAPHS)?.index ?? 0;
  return content.slice(start);
}

export function streamingPreviewText(content) {
  return streamingPreviewTail(content || '').split(/\r?\n/).filter(paragraph => paragraph.trim()).join('\n\n');
}
