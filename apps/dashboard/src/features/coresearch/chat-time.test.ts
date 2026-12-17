import { describe, expect, it } from 'vitest';
import { chatAge, messageTime } from './chat-time';

const zone = 'Europe/Rome';
const now = new Date('2026-12-17T10:00:00Z');

describe('chat times', () => {
  it('shows only the time for a message from today', () => {
    expect(messageTime('2026-12-17T08:30:00Z', zone, now)).not.toMatch(/Dec|12/);
    expect(messageTime('2026-12-17T08:30:00Z', zone, now)).toMatch(/09.30/);
  });
  it('adds the date for a message from an earlier day', () => {
    expect(messageTime('2026-12-12T08:30:00Z', zone, now)).toMatch(/12.*09.30/);
    expect(messageTime('2025-12-12T08:30:00Z', zone, now)).toMatch(/2025/);
  });
  it('counts sidebar days in the chosen time zone', () => {
    expect(chatAge('2026-12-15T10:00:00Z', zone, now)).toBe('2d');
    expect(chatAge('2026-11-13T10:00:00Z', zone, now)).toBe('34d');
    // 23:30 UTC on the 16th is already the 17th in Rome.
    expect(chatAge('2026-12-16T23:30:00Z', zone, now)).toMatch(/00.30|12.30/);
    expect(chatAge('2026-12-16T22:30:00Z', zone, now)).toBe('1d');
  });
  it('shows nothing for a missing time', () => {
    expect(chatAge('', zone, now)).toBe('');
  });
});
