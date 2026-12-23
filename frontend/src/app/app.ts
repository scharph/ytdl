import { Component, DestroyRef, computed, effect, inject, signal } from '@angular/core';
import { Title } from '@angular/platform-browser';
import { FormsModule } from '@angular/forms';
import { ConfirmationService, MessageService } from '@openng/optimus-ui/api';
import { Button } from '@openng/optimus-ui/button';
import { Checkbox } from '@openng/optimus-ui/checkbox';
import { ConfirmDialog } from '@openng/optimus-ui/confirmdialog';
import { InputText } from '@openng/optimus-ui/inputtext';
import { Message } from '@openng/optimus-ui/message';
import { ProgressBar } from '@openng/optimus-ui/progressbar';
import { Select } from '@openng/optimus-ui/select';
import { SelectButton } from '@openng/optimus-ui/selectbutton';
import { Skeleton } from '@openng/optimus-ui/skeleton';
import { Tab, TabList, TabPanel, TabPanels, Tabs } from '@openng/optimus-ui/tabs';
import { Tag } from '@openng/optimus-ui/tag';
import { Toast } from '@openng/optimus-ui/toast';
import { Api, Download, Format, MediaInfo, Status, errorMessage } from './api';
import { bytes, dateTime, duration } from './format';
import { TagEditor } from './tag-editor';

const RESOLUTIONS = [2160, 1440, 1080, 720, 480, 360];

@Component({
  imports: [
    FormsModule,
    Button,
    Checkbox,
    ConfirmDialog,
    InputText,
    Message,
    ProgressBar,
    Select,
    SelectButton,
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
  protected readonly tab = signal(location.hash === '#downloads' ? 'downloads' : 'add');
  protected readonly url = signal('');
  protected readonly loading = signal(false);
  protected readonly adding = signal(false);
  protected readonly error = signal('');
  protected readonly info = signal<MediaInfo | null>(null);
  protected readonly selected = signal<string[]>([]);
  protected readonly format = signal<Format>('mp3');
  protected readonly quality = signal('best');
  protected readonly autoTags = signal(true);
  protected readonly editing = signal<Download | null>(null);

  protected readonly formats: { label: string; value: Format }[] = [
    { label: 'MP3', value: 'mp3' },
    { label: 'M4A', value: 'm4a' },
    { label: 'Opus', value: 'opus' },
    { label: 'Video', value: 'mp4' },
  ];

  protected readonly qualities = computed(() => {
    // Playlists carry no format list, so every limit is offered for them.
    const max = this.info()?.maxHeight || Infinity;
    return [
      { label: 'Beste Qualität', value: 'best' },
      ...RESOLUTIONS.filter((r) => r <= max).map((r) => ({
        label: this.info()?.type === 'video' ? `${r}p` : `Bis ${r}p`,
        value: String(r),
      })),
    ];
  });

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
    inject(DestroyRef).onDestroy(this.api.connect());
    // Shows running downloads in the browser tab while the page is in the background.
    const title = inject(Title);
    effect(() => title.setTitle((this.pending() ? `(${this.pending()}) ` : '') + 'YT Downloader'));
  }

  protected select(tab: string | number | undefined): void {
    this.tab.set(String(tab));
    history.replaceState(null, '', tab === 'downloads' ? '#downloads' : location.pathname);
  }

  /** Starts the search right away when a link is pasted. */
  protected pasted(event: ClipboardEvent): void {
    if (/^https?:\/\/\S+$/.test(event.clipboardData?.getData('text').trim() ?? '')) {
      setTimeout(() => void this.load()); // after the field has taken the text
    }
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
      this.selected.set(info.type === 'playlist' ? (info.entries ?? []).map((e) => e.url) : []);
      if (!this.qualities().some((q) => q.value === this.quality())) this.quality.set('best');
    } catch (e) {
      this.error.set(errorMessage(e));
    } finally {
      this.loading.set(false);
    }
  }

  protected async add(): Promise<void> {
    const info = this.info();
    if (!info) return;
    const chosen = new Set(this.selected());
    const items = info.type === 'video' ? [info] : this.entries().filter((e) => chosen.has(e.url));
    this.adding.set(true);
    this.error.set('');
    try {
      const { added, skipped } = await this.api.add({
        format: this.format(),
        quality: this.quality(),
        autoTags: this.autoTags(),
        items: items.map(({ url, title, thumbnail }) => ({ url, title, thumbnail })),
      });
      this.reset();
      this.url.set('');
      this.select('downloads');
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
    this.info.set(null);
    this.error.set('');
  }
}
