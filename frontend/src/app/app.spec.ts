import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { MessageService } from '@openng/optimus-ui/api';
import { Api, Download } from './api';
import { App, videoId } from './app';
import { bytes, duration } from './format';
import { SettingsPanel } from './settings';
import { TagEditor } from './tag-editor';

const job = (over: Partial<Download>): Download => ({
  id: '1',
  url: 'u',
  title: 'Clip',
  thumbnail: '',
  uploader: '',
  duration: 1,
  format: 'mp4',
  quality: 'best',
  status: 'completed',
  progress: 100,
  speed: 0,
  eta: 0,
  createdAt: '2026-12-23T10:00:00Z',
  ...over,
});

describe('App', () => {
  let http: HttpTestingController;

  beforeEach(async () => {
    vi.stubGlobal(
      'EventSource',
      class {
        close() {}
      },
    );
    vi.stubGlobal(
      'ResizeObserver',
      class {
        observe() {}
        unobserve() {}
        disconnect() {}
      },
    );
    vi.stubGlobal('matchMedia', () => ({
      matches: false,
      addEventListener() {},
      removeEventListener() {},
    }));
    await TestBed.configureTestingModule({
      imports: [App],
      providers: [provideHttpClient(), provideHttpClientTesting()],
    }).compileComponents();
    http = TestBed.inject(HttpTestingController);
  });

  afterEach(() => {
    vi.unstubAllGlobals();
    history.replaceState(null, '', '/');
  });

  it('shows the save link only for completed downloads', async () => {
    const fixture = TestBed.createComponent(App);
    TestBed.inject(Api).downloads.set([
      job({}),
      job({ id: '2', status: 'failed', error: 'Kaputt' }),
    ]);
    await fixture.whenStable();
    const el: HTMLElement = fixture.nativeElement;
    expect([...el.querySelectorAll('a.save')].map((a) => a.getAttribute('href'))).toEqual([
      '/api/downloads/1/file',
    ]);
    expect(el.textContent).toContain('Kaputt');
    expect(document.title).toBe('YT Downloader');
    expect(el.querySelector('time')?.textContent).toContain('23.12.2026');
  });

  it('queues only the selected playlist entries', async () => {
    const fixture = TestBed.createComponent(App);
    const app = fixture.componentInstance as any;
    app.url.set('https://youtube.com/playlist?list=x');
    const loading = app.load();
    const entry = (url: string) => ({ url, title: url, thumbnail: '' });
    http
      .expectOne('/api/info')
      .flush({ type: 'playlist', title: 'P', entries: [entry('a'), entry('b')] });
    await loading;
    expect(app.multi()).toBe(true);
    expect(app.selected()).toEqual(['a', 'b']);
    app.selected.set(['b']);
    const toast = vi.spyOn(fixture.debugElement.injector.get(MessageService), 'add');
    const adding = app.add();
    const req = http.expectOne('/api/downloads');
    expect(req.request.body).toEqual({
      format: 'mp3',
      quality: 'best',
      autoTags: true,
      items: [entry('b')],
    });
    req.flush({ added: 1, skipped: 0 });
    await adding;
    expect(app.info()).toBeNull();
    expect(app.tab()).toBe('downloads');
    expect(toast).toHaveBeenCalledWith(
      expect.objectContaining({ severity: 'success', summary: '1 Download hinzugefügt' }),
    );
    expect(location.hash).toBe('#downloads');
  });

  it('searches for a keyword and preselects nothing', async () => {
    const fixture = TestBed.createComponent(App);
    const app = fixture.componentInstance as any;
    app.url.set('big buck bunny');
    const loading = app.load();
    const req = http.expectOne('/api/search');
    expect(req.request.body).toEqual({ query: 'big buck bunny' });
    req.flush({
      type: 'search',
      title: 'big buck bunny',
      entries: [{ url: 'a', title: 'Result A', uploader: 'Blender', thumbnail: '' }],
    });
    await loading;
    await fixture.whenStable();
    expect(app.selected()).toEqual([]);
    expect(app.multi()).toBe(false);
    const adding = app.add(app.entries()[0]);
    const add = http.expectOne('/api/downloads');
    expect(add.request.body.items).toEqual([{ url: 'a', title: 'Result A', thumbnail: '' }]);
    add.flush({ added: 1, skipped: 0 });
    await adding;
    expect(app.tab()).toBe('add');
    expect(app.queued().has('a')).toBe(true);
    expect(fixture.nativeElement.textContent).toContain('Suchergebnisse für „big buck bunny“');
    expect(fixture.nativeElement.textContent).toContain('Result A');
  });

  it('plays one preview at a time', async () => {
    const play = vi.spyOn(HTMLMediaElement.prototype, 'play').mockResolvedValue();
    vi.spyOn(HTMLMediaElement.prototype, 'pause').mockReturnValue();
    vi.spyOn(HTMLMediaElement.prototype, 'load').mockReturnValue();
    const fixture = TestBed.createComponent(App);
    const app = fixture.componentInstance as any;
    app.toggle('/api/preview?url=a', { title: 'A' }, 'Vorschau');
    app.toggle('/api/preview?url=b', { title: 'B', thumbnail: 't' }, 'Vorschau');
    expect(play).toHaveBeenCalledTimes(2);
    expect(app.previewing()).toBe('/api/preview?url=b');
    expect(app.audio.src).toContain('/api/preview?url=b');
    expect(app.playing()).toEqual({ title: 'B', thumbnail: 't', kind: 'Vorschau' });
    fixture.detectChanges();
    expect(fixture.nativeElement.querySelector('.player strong').textContent).toBe('B');
    fixture.nativeElement.querySelector('.player button[aria-label="Wiedergabe beenden"]').click();
    expect(app.previewing()).toBeNull();
    expect(app.playing()).toBeNull();
    expect(app.audio.hasAttribute('src')).toBe(false);
  });

  it('downloads in the first configured format and offers the others', async () => {
    const fixture = TestBed.createComponent(App);
    const app = fixture.componentInstance as any;
    http
      .expectOne('/api/settings')
      .flush({ formats: ['opus', 'mp4'], quality: '720', autoTags: false });
    await fixture.whenStable();
    app.info.set({ type: 'video', url: 'u', title: 'T', thumbnail: '' });
    expect(app.others().map((m: { label: string }) => m.label)).toEqual(['Als Video (MP4)']);
    void app.add();
    expect(http.expectOne('/api/downloads').request.body).toMatchObject({
      format: 'opus',
      autoTags: false,
    });
    app.others()[0].command();
    expect(http.expectOne('/api/downloads').request.body).toMatchObject({
      format: 'mp4',
      quality: '720',
    });
  });

  it('plays finished downloads in a row and knows what is downloaded', async () => {
    vi.spyOn(HTMLMediaElement.prototype, 'play').mockResolvedValue();
    const pause = vi.spyOn(HTMLMediaElement.prototype, 'pause').mockReturnValue();
    vi.spyOn(HTMLMediaElement.prototype, 'load').mockReturnValue();
    const fixture = TestBed.createComponent(App);
    const app = fixture.componentInstance as any;
    const job = (id: string, status: string, url: string) => ({ id, status, url, title: id });
    TestBed.inject(Api).downloads.set([
      job('1', 'completed', 'https://youtu.be/aaa'),
      job('2', 'failed', 'https://www.youtube.com/watch?v=bbb'),
      job('3', 'completed', 'https://www.youtube.com/watch?v=ccc&list=x'),
    ] as any);
    expect([...app.have()]).toEqual(['aaa', 'ccc']);
    expect(app.have().has(videoId('https://www.youtube.com/watch?v=aaa'))).toBe(true);

    app.play(TestBed.inject(Api).downloads()[0]);
    expect(app.neighbours().previous).toBeUndefined();
    expect(app.neighbours().next.id).toBe('3'); // the failed one is skipped
    vi.spyOn(HTMLMediaElement.prototype, 'paused', 'get').mockReturnValue(false);
    app.pause();
    expect(pause).toHaveBeenCalled();
    app.audio.onended();
    expect(app.playing()).toMatchObject({ title: '3', kind: 'Download' });
    app.audio.onended();
    expect(app.playing()).toBeNull();
  });

  it('empties the field and the results', async () => {
    const fixture = TestBed.createComponent(App);
    const app = fixture.componentInstance as any;
    app.url.set('abc');
    app.info.set({ type: 'search', url: '', title: 'abc', thumbnail: '', entries: [] });
    await fixture.whenStable();
    fixture.nativeElement.querySelector('button.clear').click();
    await fixture.whenStable();
    expect(app.url()).toBe('');
    expect(app.info()).toBeNull();
    expect(fixture.nativeElement.querySelector('button.clear')).toBeNull();
    expect(document.activeElement?.id).toBe('url');
  });

  it('searches, filters, sorts and draws a long list in steps', async () => {
    const fixture = TestBed.createComponent(App);
    const app = fixture.componentInstance as any;
    const jobs = Array.from({ length: 120 }, (_, i) => ({
      id: `${i}`,
      url: `https://youtu.be/${i}`,
      title: `Song ${String(i).padStart(3, '0')}`,
      status: i % 10 === 0 ? 'failed' : 'completed',
      format: 'mp3',
      createdAt: new Date(2026, 0, 1, 0, i).toISOString(),
      tags: i === 7 ? { artist: 'Queen', title: 'x', album: 'Opera' } : undefined,
    }));
    TestBed.inject(Api).downloads.set(jobs as any);
    expect(app.shown().length).toBe(50);
    expect(app.shown()[0].id).toBe('119'); // newest first
    app.more();
    expect(app.shown().length).toBe(100);
    app.narrow(app.group, 'failed');
    expect(app.limit()).toBe(50);
    expect(app.filtered().length).toBe(12);
    expect(app.groups().map((g: { label: string }) => g.label)).toEqual([
      'Alle 120',
      'Aktiv 0',
      'Fertig 108',
      'Fehler 12',
    ]);
    app.narrow(app.group, 'all');
    app.narrow(app.query, 'queen OPERA');
    expect(app.filtered().map((d: Download) => d.id)).toEqual(['7']);
    app.narrow(app.query, 'nothing like it');
    await fixture.whenStable();
    expect(fixture.nativeElement.querySelector('.empty strong').textContent).toBe(
      'Nichts gefunden',
    );
    app.narrow(app.query, '');
    app.narrow(app.order, 'title');
    expect(app.shown()[0].title).toBe('Song 000');
  });

  it('shows the server error', async () => {
    const fixture = TestBed.createComponent(App);
    const app = fixture.componentInstance as any;
    app.url.set('https://example.com/x');
    const loading = app.load();
    http
      .expectOne('/api/info')
      .flush({ error: 'nicht erlaubt' }, { status: 400, statusText: 'Bad Request' });
    await loading;
    await fixture.whenStable();
    expect(fixture.nativeElement.textContent).toContain('nicht erlaubt');
  });
});

describe('TagEditor', () => {
  it('applies a candidate and saves the edited tags', async () => {
    await TestBed.configureTestingModule({
      providers: [provideHttpClient(), provideHttpClientTesting()],
    }).compileComponents();
    const http = TestBed.inject(HttpTestingController);
    const fixture = TestBed.createComponent(TagEditor);
    fixture.componentRef.setInput('download', job({ format: 'mp3', title: 'Raw', uploader: 'Up' }));
    const closed = vi.fn();
    fixture.componentInstance.closed.subscribe(closed);
    await fixture.whenStable();
    const editor = fixture.componentInstance as any;
    expect(editor.tags()).toMatchObject({ title: 'Raw', artist: 'Up' });
    const tags = {
      title: 'T',
      artist: 'A',
      album: 'B',
      albumArtist: 'A',
      year: '1987',
      track: '1',
      genre: '',
      coverId: 'c',
    };
    editor.apply({ ...tags, duration: 3 });
    editor.set('genre', 'Pop');
    const saving = editor.save();
    const req = http.expectOne('/api/downloads/1/tags');
    expect(req.request.body).toEqual({ ...tags, genre: 'Pop' });
    req.flush(null);
    await saving;
    expect(closed).toHaveBeenCalled();
  });
});

describe('SettingsPanel', () => {
  it('reorders formats and takes a refused change back', async () => {
    await TestBed.configureTestingModule({
      providers: [provideHttpClient(), provideHttpClientTesting()],
    }).compileComponents();
    const http = TestBed.inject(HttpTestingController);
    const api = TestBed.inject(Api);
    const panel = TestBed.createComponent(SettingsPanel).componentInstance as any;
    panel.move(1, -1);
    expect(api.settings().formats).toEqual(['m4a', 'mp3', 'opus', 'mp4']);
    http.expectOne('/api/settings').flush(null);
    panel.toggle('mp4', false);
    expect(panel.rows().at(-1)).toMatchObject({ value: 'mp4', active: false });
    http.expectOne('/api/settings').flush({ error: 'nein' }, { status: 500, statusText: 'x' });
    await Promise.resolve();
    await Promise.resolve();
    expect(api.settings().formats).toContain('mp4');
    expect(panel.error()).toBe('nein');
  });
});

describe('format', () => {
  it('formats durations and sizes', () => {
    expect(duration(3725)).toBe('1:02:05');
    expect(duration(59.6)).toBe('1:00');
    expect(bytes(1_500_000)).toBe('1,5 MB');
  });
});
