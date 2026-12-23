import {
  Component,
  DestroyRef,
  WritableSignal,
  computed,
  effect,
  inject,
  signal,
} from '@angular/core';
import { Title } from '@angular/platform-browser';
import { FormsModule } from '@angular/forms';
import { ConfirmationService, MenuItem, MessageService } from '@openng/optimus-ui/api';
import { Button } from '@openng/optimus-ui/button';
import { Checkbox } from '@openng/optimus-ui/checkbox';
import { ConfirmDialog } from '@openng/optimus-ui/confirmdialog';
import { InputText } from '@openng/optimus-ui/inputtext';
import { Message } from '@openng/optimus-ui/message';
import { ProgressBar } from '@openng/optimus-ui/progressbar';
import { Select } from '@openng/optimus-ui/select';
import { SelectButton } from '@openng/optimus-ui/selectbutton';
import { SplitButton } from '@openng/optimus-ui/splitbutton';
import { Skeleton } from '@openng/optimus-ui/skeleton';
import { Tab, TabList, TabPanel, TabPanels, Tabs } from '@openng/optimus-ui/tabs';
import { Tag } from '@openng/optimus-ui/tag';
import { Toast } from '@openng/optimus-ui/toast';
import { Api, Download, FORMAT_LABELS, Format, MediaInfo, Status, errorMessage } from './api';
import { bytes, dateTime, duration } from './format';
import { Seen } from './seen';
import { SettingsPanel } from './settings';
import { TagEditor } from './tag-editor';

/** The video's ID, so that the different spellings of a link compare equal. */
export function videoId(url: string): string {
  try {
    const u = new URL(url);
    const id =
      u.searchParams.get('v') ??
      (u.hostname === 'youtu.be'
        ? u.pathname.slice(1)
        : /^\/(?:shorts|embed|live)\/([^/]+)/.exec(u.pathname)?.[1]);
    return id || url;
  } catch {
    return url;
  }
}

type Group = 'all' | 'active' | 'done' | 'failed';
type Order = 'new' | 'old' | 'title';

const GROUPS: Record<Group, (s: Status) => boolean> = {
  all: () => true,
  active: (s) => s === 'queued' || s === 'downloading' || s === 'processing',
  done: (s) => s === 'completed',
  failed: (s) => s === 'failed' || s === 'canceled',
};

/** Rows added to the page at a time. */
const PAGE = 50;

interface Playing {
  title: string;
  thumbnail?: string;
  kind: 'Vorschau' | 'Download';
}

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
    Seen,
    Select,
    SelectButton,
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
  /** What the player in the header shows. */
  protected readonly playing = signal<Playing | null>(null);
  protected readonly elapsed = signal(0);
  /** Length in seconds; 0 for a preview, which is a stream of unknown length. */
  protected readonly total = signal(0);
  protected readonly paused = signal(false);
  /** The finished downloads before and after the one that is playing. */
  protected readonly neighbours = computed(() => {
    const list = this.filtered().filter((d) => d.status === 'completed');
    const at = list.findIndex((d) => this.api.fileUrl(d.id) === this.previewing());
    return at < 0 ? {} : { previous: list[at - 1], next: list[at + 1] };
  });
  /** Videos that are in the queue or downloaded already. */
  protected readonly have = computed(
    () =>
      new Set(
        this.api
          .downloads()
          .filter((d) => d.status !== 'failed' && d.status !== 'canceled')
          .map((d) => videoId(d.url)),
      ),
  );
  protected readonly videoId = videoId;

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

  // The downloads list: what is shown of it, and in which order.
  protected readonly query = signal('');
  protected readonly group = signal<Group>('all');
  protected readonly order = signal<Order>('new');
  protected readonly compact = signal(localStorage.getItem('compact') === '1');
  /** Rows in the page. A long list is drawn in steps, as the reader scrolls. */
  protected readonly limit = signal(PAGE);
  protected readonly orders: { label: string; value: Order }[] = [
    { label: 'Neueste zuerst', value: 'new' },
    { label: 'Älteste zuerst', value: 'old' },
    { label: 'Titel A–Z', value: 'title' },
  ];
  protected readonly groups = computed(() => {
    const count = (g: Group) => this.api.downloads().filter((d) => GROUPS[g](d.status)).length;
    return (
      [
        ['all', 'Alle'],
        ['active', 'Aktiv'],
        ['done', 'Fertig'],
        ['failed', 'Fehler'],
      ] as const
    ).map(([value, label]) => ({ value, label: `${label} ${count(value)}` }));
  });
  protected readonly filtered = computed(() => {
    const words = this.query().toLowerCase().split(/\s+/).filter(Boolean);
    const list = this.api.downloads().filter((d) => {
      if (!GROUPS[this.group()](d.status)) return false;
      if (!words.length) return true;
      const text = [d.title, d.uploader, d.tags?.title, d.tags?.artist, d.tags?.album]
        .join(' ')
        .toLowerCase();
      return words.every((w) => text.includes(w));
    });
    const date = (d: Download) => d.finishedAt ?? d.createdAt ?? '';
    switch (this.order()) {
      case 'title':
        return list.sort((a, b) => a.title.localeCompare(b.title, 'de'));
      case 'old':
        return list.sort((a, b) => date(a).localeCompare(date(b)));
      default:
        return list.sort((a, b) => date(b).localeCompare(date(a)));
    }
  });
  protected readonly shown = computed(() => this.filtered().slice(0, this.limit()));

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
    this.audio.onended = () => {
      // Finished downloads play one after the other, like an album.
      const next = this.playing()?.kind === 'Download' && this.neighbours().next;
      if (next) this.play(next);
      else this.stop();
    };
    this.audio.onpause = () => this.paused.set(true);
    this.audio.onplay = () => this.paused.set(false);
    this.audio.ondurationchange = () =>
      this.total.set(Number.isFinite(this.audio.duration) ? Math.floor(this.audio.duration) : 0);
    this.audio.ontimeupdate = () => {
      // Whole seconds only, so that the header is not redrawn four times a second.
      const seconds = Math.floor(this.audio.currentTime);
      if (seconds !== this.elapsed()) this.elapsed.set(seconds);
    };
    this.audio.onerror = () => {
      const src = this.previewing();
      if (!src) return;
      const preview = this.playing()?.kind === 'Vorschau';
      this.stop();
      this.error.set(
        preview ? 'Die Vorschau ist fehlgeschlagen.' : 'Die Datei lässt sich nicht abspielen.',
      );
      // The audio element does not say why, so ask the server for its reason.
      if (preview) {
        void this.api.previewError(src).then((reason) => {
          if (this.previewing()) return; // something else plays by now
          this.error.set(
            reason
              ? `Die Vorschau ist fehlgeschlagen: ${reason}`
              : 'Dieser Browser kann die Vorschau nicht abspielen.',
          );
        });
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

  protected toggle(
    src: string,
    media: { title: string; thumbnail?: string },
    kind: Playing['kind'],
  ): void {
    if (this.previewing() === src) {
      this.stop();
      return;
    }
    this.error.set('');
    this.previewing.set(src);
    this.playing.set({ title: media.title, thumbnail: media.thumbnail, kind });
    this.elapsed.set(0);
    this.total.set(0);
    this.paused.set(false);
    this.buffering.set(true);
    this.audio.src = src;
    // Rejections are reported by onerror; stopping early is not an error.
    this.audio.play()?.catch(() => undefined);
  }

  protected play(d: Download | undefined): void {
    if (!d) return;
    // The tags name the song; the video's title is often longer and noisier.
    const title = d.tags?.title
      ? [d.tags.artist, d.tags.title].filter(Boolean).join(' – ')
      : d.title;
    this.toggle(this.api.fileUrl(d.id), { title, thumbnail: d.thumbnail }, 'Download');
  }

  protected pause(): void {
    if (this.audio.paused) this.audio.play()?.catch(() => undefined);
    else this.audio.pause();
  }

  protected seek(seconds: number): void {
    this.audio.currentTime = seconds;
    this.elapsed.set(Math.floor(seconds));
  }

  protected stop(): void {
    if (!this.previewing()) return;
    this.previewing.set(null);
    this.playing.set(null);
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
      accept: () => {
        if (this.previewing() === this.api.fileUrl(d.id)) this.stop();
        void this.run(this.api.remove(d.id, true));
      },
    });
  }

  /** Changes search, filter or order and starts again at the top of the list. */
  protected narrow<T>(what: WritableSignal<T>, value: T): void {
    what.set(value);
    this.limit.set(PAGE);
  }

  protected more(): void {
    this.limit.update((n) => n + PAGE);
  }

  protected setCompact(on: boolean): void {
    this.compact.set(on);
    localStorage.setItem('compact', on ? '1' : '0');
  }

  protected tagSummary(d: Download): string {
    const t = d.tags;
    return t ? [t.artist, t.title, t.album, t.year].filter(Boolean).join(' · ') : '';
  }

  /** Clears finished entries from the list. The files stay on disk. */
  protected clearFinished(): void {
    void this.run(Promise.all(this.finished().map((d) => this.api.remove(d.id, false))));
  }

  /** Empties the field and the results, ready for the next search. */
  protected clear(input: HTMLInputElement): void {
    this.url.set('');
    this.reset();
    input.focus();
  }

  private reset(): void {
    this.queued.set(new Set());
    this.info.set(null);
    this.error.set('');
  }
}
