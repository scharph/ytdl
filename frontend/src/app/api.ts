import { HttpClient, HttpErrorResponse } from '@angular/common/http';
import { Injectable, inject, signal } from '@angular/core';
import { firstValueFrom } from 'rxjs';

export type Format = 'mp4' | 'mp3' | 'm4a' | 'opus';

export const ALL_FORMATS: Format[] = ['mp3', 'm4a', 'opus', 'mp4'];
export const FORMAT_LABELS: Record<Format, string> = {
  mp3: 'MP3',
  m4a: 'M4A',
  opus: 'Opus',
  mp4: 'Video (MP4)',
};

export interface Settings {
  /** Offered formats; the first one is the default. */
  formats: Format[];
  quality: string;
  autoTags: boolean;
  /** Sorts tagged audio files into Artist/Album folders. */
  organize: boolean;
}
export type Status = 'queued' | 'downloading' | 'processing' | 'completed' | 'failed' | 'canceled';

export interface MediaInfo {
  type: 'video' | 'playlist' | 'search';
  url: string;
  title: string;
  uploader: string;
  thumbnail: string;
  duration: number;
  maxHeight: number;
  entries?: MediaInfo[];
  truncated?: boolean;
}

export interface Tags {
  title: string;
  artist: string;
  album: string;
  albumArtist: string;
  year: string;
  track: string;
  genre: string;
  /** MusicBrainz release group. Empty keeps the embedded cover. */
  coverId?: string;
}

export interface Candidate extends Tags {
  duration: number;
}

export interface Download {
  id: string;
  url: string;
  title: string;
  thumbnail: string;
  uploader: string;
  duration: number;
  format: Format;
  quality: string;
  status: Status;
  progress: number;
  speed: number;
  eta: number;
  filename?: string;
  size?: number;
  error?: string;
  createdAt: string;
  finishedAt?: string;
  tags?: Tags;
  tagStatus?: 'matched' | 'none' | 'failed' | 'edited';
}

export interface AddRequest {
  format: Format;
  quality: string;
  autoTags: boolean;
  items: { url: string; title: string; thumbnail: string }[];
}

@Injectable({ providedIn: 'root' })
export class Api {
  private readonly http = inject(HttpClient);
  readonly downloads = signal<Download[]>([]);
  readonly connected = signal(true);
  /** The server's defaults, until the stored settings have arrived. */
  readonly settings = signal<Settings>({
    formats: ALL_FORMATS,
    quality: 'best',
    autoTags: true,
    organize: true,
  });

  /** Keeps `downloads` in sync. EventSource reconnects on its own. */
  connect(): () => void {
    const source = new EventSource('/api/events');
    source.onopen = () => this.connected.set(true);
    source.onmessage = (e) => this.downloads.set(JSON.parse(e.data));
    source.onerror = () => this.connected.set(false);
    return () => source.close();
  }

  async loadSettings(): Promise<void> {
    this.settings.set(await firstValueFrom(this.http.get<Settings>('/api/settings')));
  }

  /** Shows the change at once and takes it back if the server refuses it. */
  async saveSettings(settings: Settings): Promise<void> {
    const before = this.settings();
    this.settings.set(settings);
    try {
      await firstValueFrom(this.http.put('/api/settings', settings));
    } catch (e) {
      this.settings.set(before);
      throw e;
    }
  }

  /** Asks the server why a preview does not play; empty if the server can deliver it. */
  async previewError(src: string): Promise<string> {
    const abort = new AbortController();
    try {
      const response = await fetch(src, { signal: abort.signal });
      return response.ok ? '' : ((await response.json()).error ?? '');
    } catch {
      return '';
    } finally {
      abort.abort(); // only the status matters, not the audio
    }
  }

  info(url: string): Promise<MediaInfo> {
    return firstValueFrom(this.http.post<MediaInfo>('/api/info', { url }));
  }

  search(query: string): Promise<MediaInfo> {
    return firstValueFrom(this.http.post<MediaInfo>('/api/search', { query }));
  }

  add(request: AddRequest): Promise<{ added: number; skipped: number }> {
    return firstValueFrom(
      this.http.post<{ added: number; skipped: number }>('/api/downloads', request),
    );
  }

  cancel(id: string): Promise<unknown> {
    return firstValueFrom(this.http.post(`/api/downloads/${id}/cancel`, null));
  }

  retry(id: string): Promise<unknown> {
    return firstValueFrom(this.http.post(`/api/downloads/${id}/retry`, null));
  }

  remove(id: string, file: boolean): Promise<unknown> {
    return firstValueFrom(this.http.delete(`/api/downloads/${id}`, { params: { file } }));
  }

  searchMetadata(title: string, artist: string): Promise<Candidate[]> {
    return firstValueFrom(
      this.http.get<Candidate[]>('/api/metadata', { params: { title, artist } }),
    );
  }

  setTags(id: string, tags: Tags): Promise<unknown> {
    return firstValueFrom(this.http.put(`/api/downloads/${id}/tags`, tags));
  }

  /** Audio stream of a video that is not downloaded yet. */
  previewUrl(url: string): string {
    return `/api/preview?url=${encodeURIComponent(url)}`;
  }

  fileUrl(id: string): string {
    return `/api/downloads/${id}/file`;
  }
}

export function errorMessage(e: unknown): string {
  if (e instanceof HttpErrorResponse) {
    return e.error?.error ?? 'Der Server ist nicht erreichbar.';
  }
  return String(e);
}
