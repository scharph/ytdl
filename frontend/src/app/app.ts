import { Component, DestroyRef, computed, effect, inject, signal } from '@angular/core';
import { Title } from '@angular/platform-browser';
import { FormsModule } from '@angular/forms';
import { ConfirmationService, MenuItem, MessageService } from '@openng/optimus-ui/api';
import { Button } from '@openng/optimus-ui/button';
import { Checkbox } from '@openng/optimus-ui/checkbox';
import { ConfirmDialog } from '@openng/optimus-ui/confirmdialog';
import { InputText } from '@openng/optimus-ui/inputtext';
import { Message } from '@openng/optimus-ui/message';
import { ProgressBar } from '@openng/optimus-ui/progressbar';
import { SplitButton } from '@openng/optimus-ui/splitbutton';
import { Skeleton } from '@openng/optimus-ui/skeleton';
import { Tab, TabList, TabPanel, TabPanels, Tabs } from '@openng/optimus-ui/tabs';
import { Tag } from '@openng/optimus-ui/tag';
import { Toast } from '@openng/optimus-ui/toast';
import { Api, Download, FORMAT_LABELS, Format, MediaInfo, Status, errorMessage } from './api';
import { bytes, dateTime, duration } from './format';
import { SettingsPanel } from './settings';
import { TagEditor } from './tag-editor';

@Component({
  imports: [
    FormsModule,
    Button,
    Checkbox,
    ConfirmDialog,
    InputText,
    Message,
    ProgressBar,
    SettingsPanel,
    SplitButton,
    Skeleton,
    Tab,
    TabList,
    TabPanel,
    TabPanels,
    Tabs,
    Tag,
    TagEditor,
    Toast,
  ],
  providers: [ConfirmationService, MessageService],
  selector: 'app-root',
  styleUrl: './app.css',
  templateUrl: './app.html',
})
export class App {
  protected readonly api = inject(Api);
  private readonly confirmation = inject(ConfirmationService);
  private readonly messages = inject(MessageService);

  // Kept in the URL so that a reload stays on the same tab.
  protected readonly tab = signal(
    ['downloads', 'settings'].includes(location.hash.slice(1)) ? location.hash.slice(1) : 'add',
  );
  protected readonly url = signal('');
  protected readonly loading = signal(false);
  protected readonly adding = signal(false);
  protected readonly error = signal('');
  protected readonly info = signal<MediaInfo | null>(null);
  protected readonly selected = signal<string[]>([]);
  /** Checkboxes and one button for all, instead of a button per row. */
  protected readonly multi = signal(false);
  protected readonly queued = signal<ReadonlySet<string>>(new Set());
  protected readonly addingUrl = signal<string | null>(null);
  protected readonly editing = signal<Download | null>(null);

  // One shared player, so that starting a preview stops the previous one.
  private readonly audio = new Audio();
  protected readonly previewing = signal<string | null>(null);
  protected readonly buffering = signal(false);

  /** The download button's format; the others are in its menu. */
  protected readonly primary = computed(() => this.api.settings().formats[0]);
  protected readonly others = computed<MenuItem[]>(() =>
    this.api
      .settings()
      .formats.slice(1)
      .map((f) => ({
        label: `Als ${FORMAT_LABELS[f]}`,
        command: () => void this.add(this.menuTarget, f),
      })),
  );
  /** The list entry whose format menu is open; none for the video or the selection. */
  protected menuTarget: MediaInfo | undefined;

  protected readonly entries = computed(() => this.info()?.entries ?? []);
  protected readonly allSelected = computed(
    () => this.entries().length > 0 && this.selected().length === this.entries().length,
  );
  protected readonly finished = computed(() =>
    this.api.downloads().filter((d) => ['completed', 'failed', 'canceled'].includes(d.status)),
  );

  protected readonly pending = computed(() => this.api.downloads().length - this.finished().length);

  protected readonly duration = duration;
  protected readonly bytes = bytes;
  protected readonly dateTime = dateTime;

  protected readonly status: Record<
    Status,
    { label: string; severity: 'secondary' | 'info' | 'warn' | 'success' | 'danger' }
  > = {
    queued: { label: 'Wartet', severity: 'secondary' },
    downloading: { label: 'Lädt', severity: 'info' },
    processing: { label: 'Wird verarbeitet', severity: 'warn' },
    completed: { label: 'Fertig', severity: 'success' },
    failed: { label: 'Fehlgeschlagen', severity: 'danger' },
    canceled: { label: 'Abgebrochen', severity: 'secondary' },
  };

  constructor() {
    const destroyRef = inject(DestroyRef);
    destroyRef.onDestroy(this.api.connect());
    this.api.loadSettings().catch((e) => this.error.set(errorMessage(e)));
    destroyRef.onDestroy(() => this.stop());
    this.audio.onplaying = () => this.buffering.set(false);
    this.audio.onwaiting = () => this.buffering.set(true);
    this.audio.onended = () => this.stop();
    this.audio.onerror = () => {
      if (this.previewing()) {
        this.error.set('Die Wiedergabe ist fehlgeschlagen.');
        this.stop();
      }
    };
    // Shows running downloads in the browser tab while the page is in the background.
    const title = inject(Title);
    effect(() => title.setTitle((this.pending() ? `(${this.pending()}) ` : '') + 'YT Downloader'));
  }

  protected select(tab: string | number | undefined): void {
    this.tab.set(String(tab));
    history.replaceState(null, '', tab === 'add' ? location.pathname : `#${tab}`);
  }

  protected toggle(src: string): void {
    if (this.previewing() === src) {
      this.stop();
      return;
    }
    this.error.set('');
    this.previewing.set(src);
    this.buffering.set(true);
    this.audio.src = src;
    // Rejections are reported by onerror; stopping early is not an error.
    this.audio.play()?.catch(() => undefined);
  }

  private stop(): void {
    if (!this.previewing()) return;
    this.previewing.set(null);
    this.buffering.set(false);
    this.audio.pause();
    this.audio.removeAttribute('src');
    this.audio.load(); // ends the stream on the server
  }

  /** Starts the search right away when a link is pasted. */
  protected pasted(event: ClipboardEvent): void {
    if (/^https?:\/\/\S+$/.test(event.clipboardData?.getData('text').trim() ?? '')) {
      setTimeout(() => void this.load()); // after the field has taken the text
    }
  }

  protected label(format: Format): string {
    return FORMAT_LABELS[format];
  }

  protected percent(progress: number): string {
    return `${Math.round(progress)} %`;
  }

  protected async load(): Promise<void> {
    const url = this.url().trim();
    if (!url || this.loading()) return;
    this.reset();
    this.loading.set(true);
    try {
      // Anything that is not a link is a search on YouTube.
      const info = await (/^https?:\/\//i.test(url) ? this.api.info(url) : this.api.search(url));
      this.info.set(info);
      // A playlist is usually wanted as a whole, search results are not.
      this.multi.set(info.type === 'playlist');
      this.selected.set(info.type === 'playlist' ? (info.entries ?? []).map((e) => e.url) : []);
    } catch (e) {
      this.error.set(errorMessage(e));
    } finally {
      this.loading.set(false);
    }
  }

  /** Queues one list entry, or without an argument the video or the selection. */
  protected async add(entry?: MediaInfo, format = this.primary()): Promise<void> {
    const info = this.info();
    if (!info) return;
    const chosen = new Set(this.selected());
    const items =
      entry || info.type === 'video'
        ? [entry ?? info]
        : this.entries().filter((e) => chosen.has(e.url));
    if (entry) this.addingUrl.set(entry.url);
    else this.adding.set(true);
    this.error.set('');
    try {
      const { added, skipped } = await this.api.add({
        format,
        quality: this.api.settings().quality,
        autoTags: this.api.settings().autoTags,
        items: items.map(({ url, title, thumbnail }) => ({ url, title, thumbnail })),
      });
      if (entry) {
        // Stay on the list, so that more entries can follow.
        this.queued.update((q) => new Set(q).add(entry.url));
      } else {
        this.reset();
        this.url.set('');
        this.select('downloads');
      }
      this.messages.add({
        severity: added ? 'success' : 'info',
        summary: added === 1 ? '1 Download hinzugefügt' : `${added} Downloads hinzugefügt`,
        detail: skipped ? `${skipped} bereits in der Warteschlange` : undefined,
        life: 4000,
      });
    } catch (e) {
      this.error.set(errorMessage(e));
    } finally {
      this.adding.set(false);
      this.addingUrl.set(null);
    }
  }

  protected toggleAll(checked: boolean): void {
    this.selected.set(checked ? this.entries().map((e) => e.url) : []);
  }

  protected async run(action: Promise<unknown>): Promise<void> {
    this.error.set('');
    try {
      await action;
    } catch (e) {
      this.error.set(errorMessage(e));
    }
  }

  protected remove(d: Download): void {
    if (d.status !== 'completed') {
      void this.run(this.api.remove(d.id, false));
      return;
    }
    this.confirmation.confirm({
      header: 'Datei löschen?',
      message: `„${d.title}“ wird vom Server gelöscht. Das lässt sich nicht rückgängig machen.`,
      acceptLabel: 'Datei löschen',
      rejectLabel: 'Behalten',
      acceptButtonProps: { severity: 'danger' },
      rejectButtonProps: { severity: 'secondary', outlined: true },
      accept: () => void this.run(this.api.remove(d.id, true)),
    });
  }

  protected tagSummary(d: Download): string {
    const t = d.tags;
    return t ? [t.artist, t.title, t.album, t.year].filter(Boolean).join(' · ') : '';
  }

  /** Clears finished entries from the list. The files stay on disk. */
  protected clearFinished(): void {
    void this.run(Promise.all(this.finished().map((d) => this.api.remove(d.id, false))));
  }

  private reset(): void {
    this.queued.set(new Set());
    this.stop();
    this.info.set(null);
    this.error.set('');
  }
}
