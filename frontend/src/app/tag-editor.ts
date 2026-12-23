import { Component, inject, input, linkedSignal, output, signal } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { Button } from '@openng/optimus-ui/button';
import { Dialog } from '@openng/optimus-ui/dialog';
import { InputText } from '@openng/optimus-ui/inputtext';
import { Message } from '@openng/optimus-ui/message';
import { Api, Candidate, Download, Tags, errorMessage } from './api';
import { duration } from './format';

@Component({
  imports: [FormsModule, Button, Dialog, InputText, Message],
  selector: 'app-tag-editor',
  styleUrl: './tag-editor.css',
  templateUrl: './tag-editor.html',
})
export class TagEditor {
  private readonly api = inject(Api);
  readonly download = input.required<Download>();
  readonly closed = output<void>();

  // Only the job's identity matters: live updates must not discard edits.
  protected readonly tags = linkedSignal<Download, Tags>({
    source: this.download,
    computation: (d, previous) =>
      previous?.source.id === d.id
        ? previous.value
        : {
            title: d.title,
            artist: d.uploader,
            album: '',
            albumArtist: '',
            year: '',
            track: '',
            genre: '',
            ...d.tags,
            coverId: '',
          },
  });
  protected readonly candidates = signal<Candidate[] | null>(null);
  protected readonly searching = signal(false);
  protected readonly saving = signal(false);
  protected readonly error = signal('');
  protected readonly duration = duration;

  protected readonly fields: { key: keyof Tags; label: string; numeric?: boolean }[] = [
    { key: 'title', label: 'Titel' },
    { key: 'artist', label: 'Interpret' },
    { key: 'album', label: 'Album' },
    { key: 'albumArtist', label: 'Albuminterpret' },
    { key: 'year', label: 'Jahr', numeric: true },
    { key: 'track', label: 'Titelnummer', numeric: true },
    { key: 'genre', label: 'Genre' },
  ];

  protected set(key: keyof Tags, value: string): void {
    this.tags.update((t) => ({ ...t, [key]: value }));
  }

  protected apply({ duration: _, ...tags }: Candidate): void {
    this.tags.set(tags);
    this.candidates.set(null);
  }

  protected cover(id: string): string {
    return `https://coverartarchive.org/release-group/${id}/front-250`;
  }

  protected async search(): Promise<void> {
    this.error.set('');
    this.searching.set(true);
    try {
      this.candidates.set(await this.api.searchMetadata(this.tags().title, this.tags().artist));
    } catch (e) {
      this.error.set(errorMessage(e));
    } finally {
      this.searching.set(false);
    }
  }

  protected async save(): Promise<void> {
    this.error.set('');
    this.saving.set(true);
    try {
      await this.api.setTags(this.download().id, this.tags());
      this.closed.emit();
    } catch (e) {
      this.error.set(errorMessage(e));
    } finally {
      this.saving.set(false);
    }
  }
}
