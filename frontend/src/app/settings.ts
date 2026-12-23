import { Component, computed, inject, signal } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { Button } from '@openng/optimus-ui/button';
import { Checkbox } from '@openng/optimus-ui/checkbox';
import { Message } from '@openng/optimus-ui/message';
import { Select } from '@openng/optimus-ui/select';
import { Tag } from '@openng/optimus-ui/tag';
import { ALL_FORMATS, Api, FORMAT_LABELS, Format, Settings, errorMessage } from './api';

@Component({
  imports: [FormsModule, Button, Checkbox, Message, Select, Tag],
  selector: 'app-settings',
  styleUrl: './settings.css',
  templateUrl: './settings.html',
})
export class SettingsPanel {
  protected readonly api = inject(Api);
  protected readonly error = signal('');

  /** Active formats in their order, then the inactive ones. */
  protected readonly rows = computed(() => {
    const active = this.api.settings().formats;
    return [...active, ...ALL_FORMATS.filter((f) => !active.includes(f))].map((value) => ({
      value,
      label: FORMAT_LABELS[value],
      active: active.includes(value),
    }));
  });

  protected readonly qualities = [
    { label: 'Beste verfügbare', value: 'best' },
    ...[2160, 1440, 1080, 720, 480, 360].map((r) => ({ label: `Bis ${r}p`, value: String(r) })),
  ];

  protected toggle(format: Format, active: boolean): void {
    const formats = this.api.settings().formats;
    this.update({ formats: active ? [...formats, format] : formats.filter((f) => f !== format) });
  }

  protected move(index: number, by: -1 | 1): void {
    const formats = [...this.api.settings().formats];
    [formats[index], formats[index + by]] = [formats[index + by], formats[index]];
    this.update({ formats });
  }

  protected update(change: Partial<Settings>): void {
    this.error.set('');
    this.api
      .saveSettings({ ...this.api.settings(), ...change })
      .catch((e) => this.error.set(errorMessage(e)));
  }
}
