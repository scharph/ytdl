import { DestroyRef, Directive, ElementRef, inject, output } from '@angular/core';

/** Tells when its element comes near the visible part of the page. */
@Directive({ selector: '[appSeen]' })
export class Seen {
  readonly appSeen = output<void>();

  constructor() {
    if (typeof IntersectionObserver === 'undefined') return;
    const observer = new IntersectionObserver(
      (entries) => entries.some((e) => e.isIntersecting) && this.appSeen.emit(),
      { rootMargin: '800px' }, // before the reader gets there
    );
    observer.observe(inject<ElementRef<Element>>(ElementRef).nativeElement);
    inject(DestroyRef).onDestroy(() => observer.disconnect());
  }
}
