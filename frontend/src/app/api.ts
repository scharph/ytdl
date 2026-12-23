import { HttpClient, HttpErrorResponse } from '@angular/common/http';
import { Injectable, inject, signal } from '@angular/core';
import { firstValueFrom } from 'rxjs';

export type Format = 'mp4' | 'mp3' | 'm4a' | 'opus';
export type Status = 'queued' | 'downloading' | 'processing' | 'completed' | 'failed' | 'canceled';

export interface MediaInfo {
  type: 'video' | 'playlist';
  url: string;
  title: string;
  uploader: string;
  thumbnail: string;
  duration: number;
  maxHeight: number;
  entries?: MediaInfo[];
  truncated?: boolean;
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
}

export interface AddRequest {
  format: Format;
  quality: string;
  items: { url: string; title: string; thumbnail: string }[];
}

@Injectable({ providedIn: 'root' })
export class Api {
  private readonly http = inject(HttpClient);
  readonly downloads = signal<Download[]>([]);
  readonly connected = signal(true);

  /** Keeps `downloads` in sync. EventSource reconnects on its own. */
  connect(): () => void {
    const source = new EventSource('/api/events');
    source.onopen = () => this.connected.set(true);
    source.onmessage = (e) => this.downloads.set(JSON.parse(e.data));
    source.onerror = () => this.connected.set(false);
    return () => source.close();
  }

  info(url: string): Promise<MediaInfo> {
    return firstValueFrom(this.http.post<MediaInfo>('/api/info', { url }));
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
