const LABEL_HEIGHT = 18;
const LABEL_GAP = 4;
const MAX_OFFSET_RINGS = 10;

function overlaps(a, b) {
  return a.left < b.right && a.right > b.left && a.top < b.bottom && a.bottom > b.top;
}

export function arrangeEdgeLabels(labels) {
  const placed = [];

  return labels.map(label => {
    const length = Math.hypot(label.dx, label.dy) || 1;
    const nx = -label.dy / length;
    const ny = label.dx / length;
    const width = label.width + 12;
    const candidates = [0];
    for (let ring = 1; ring <= MAX_OFFSET_RINGS; ring++) candidates.push(ring * (LABEL_HEIGHT + LABEL_GAP), -ring * (LABEL_HEIGHT + LABEL_GAP));

    for (const offset of candidates) {
      const x = label.x + nx * offset;
      const y = label.y + ny * offset;
      const bounds = { left: x - width / 2, right: x + width / 2, top: y - LABEL_HEIGHT / 2, bottom: y + LABEL_HEIGHT / 2 };
      if (placed.some(other => overlaps(bounds, other))) continue;
      placed.push(bounds);
      return { ...label, x, y, width, height: LABEL_HEIGHT, visible: true };
    }

    return { ...label, visible: false };
  });
}
