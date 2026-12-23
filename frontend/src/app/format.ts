export function duration(seconds: number): string {
  const s = Math.round(seconds);
  const pad = (n: number) => String(n).padStart(2, '0');
  const h = Math.floor(s / 3600);
  const m = Math.floor(s / 60) % 60;
  return h ? `${h}:${pad(m)}:${pad(s % 60)}` : `${m}:${pad(s % 60)}`;
}

export function bytes(n: number): string {
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  let i = 0;
  while (n >= 1000 && i < units.length - 1) {
    n /= 1000;
    i++;
  }
  return `${n.toLocaleString('de', { maximumFractionDigits: i > 1 ? 1 : 0 })} ${units[i]}`;
}

const dateFormat = new Intl.DateTimeFormat('de', { dateStyle: 'medium', timeStyle: 'short' });

export function dateTime(iso: string): string {
  return dateFormat.format(new Date(iso));
}
