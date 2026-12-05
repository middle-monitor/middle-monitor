import type { Roast } from '../api';

const WIDTH = 1200;
const HEIGHT = 630;

const scoreColor = (score: number) => (score >= 80 ? '#10b981' : score >= 50 ? '#f59e0b' : '#ec4899');

// Splits text into lines that fit maxWidth, stopping at maxLines with an ellipsis.
function wrap(ctx: CanvasRenderingContext2D, text: string, maxWidth: number, maxLines: number): string[] {
  const lines: string[] = [];
  let line = '';
  for (const word of text.split(/\s+/)) {
    const next = line ? `${line} ${word}` : word;
    if (!line || ctx.measureText(next).width <= maxWidth) {
      line = next;
      continue;
    }
    lines.push(line);
    line = word;
    if (lines.length === maxLines) break;
  }
  if (lines.length < maxLines && line) lines.push(line);
  if (lines.length === maxLines && lines.join(' ').length < text.length) {
    lines[maxLines - 1] = lines[maxLines - 1].replace(/\s*\S*$/, '') + '…';
  }
  return lines;
}

/** Draws the share card of a roast and returns it as a PNG blob. */
export function renderRoastCard(roast: Roast, host: string, title: string): Promise<Blob | null> {
  const canvas = document.createElement('canvas');
  canvas.width = WIDTH;
  canvas.height = HEIGHT;
  const ctx = canvas.getContext('2d');
  if (!ctx) return Promise.resolve(null);

  ctx.fillStyle = '#09090b';
  ctx.fillRect(0, 0, WIDTH, HEIGHT);
  ctx.fillStyle = '#8b5cf6';
  ctx.fillRect(0, 0, WIDTH, 8);

  const font = (weight: number, size: number) => `${weight} ${size}px Inter, system-ui, sans-serif`;
  ctx.textBaseline = 'top';
  ctx.fillStyle = '#a1a1aa';
  ctx.font = font(700, 26);
  ctx.fillText(title.toUpperCase(), 72, 64);
  ctx.fillStyle = '#f4f4f5';
  ctx.font = font(700, 54);
  ctx.fillText(wrap(ctx, host, 760, 1)[0] ?? host, 72, 108);

  const color = scoreColor(roast.score);
  ctx.strokeStyle = '#27272a';
  ctx.lineWidth = 18;
  ctx.beginPath();
  ctx.arc(1010, 170, 92, 0, Math.PI * 2);
  ctx.stroke();
  ctx.strokeStyle = color;
  ctx.beginPath();
  ctx.arc(1010, 170, 92, -Math.PI / 2, -Math.PI / 2 + (Math.PI * 2 * roast.score) / 100);
  ctx.stroke();
  ctx.fillStyle = '#f4f4f5';
  ctx.font = font(800, 72);
  ctx.textAlign = 'center';
  ctx.fillText(String(roast.score), 1010, 128);
  ctx.fillStyle = '#a1a1aa';
  ctx.font = font(600, 24);
  ctx.fillText('/ 100', 1010, 206);
  ctx.textAlign = 'left';

  ctx.fillStyle = '#e4e4e7';
  ctx.font = font(500, 32);
  wrap(ctx, roast.roast, 1056, 6).forEach((line, i) => ctx.fillText(line, 72, 300 + i * 44));

  ctx.fillStyle = '#a1a1aa';
  ctx.font = font(600, 24);
  ctx.fillText('middlemonitor.io/roast', 72, HEIGHT - 60);

  return new Promise((resolve) => canvas.toBlob(resolve, 'image/png'));
}
