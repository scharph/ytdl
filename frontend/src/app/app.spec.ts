import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { MessageService } from '@openng/optimus-ui/api';
import { Api, Download } from './api';
import { App } from './app';
import { bytes, duration } from './format';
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
    expect(fixture.nativeElement.textContent).toContain('Suchergebnisse für „big buck bunny“');
    expect(fixture.nativeElement.textContent).toContain('Result A');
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

describe('format', () => {
  it('formats durations and sizes', () => {
    expect(duration(3725)).toBe('1:02:05');
    expect(duration(59.6)).toBe('1:00');
    expect(bytes(1_500_000)).toBe('1,5 MB');
  });
});
