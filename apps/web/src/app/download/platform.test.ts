import { describe, expect, it } from 'vitest';
import { detectOS, downloadPlatform, userAgentPlatform } from './platform';

describe('download platform', () => {
  it('matches supported operating systems and architectures without guessing', () => {
    expect(downloadPlatform('macOS', 'arm')).toBe('mac-arm64');
    expect(downloadPlatform('macOS', 'x86')).toBe('mac-x64');
    expect(downloadPlatform('Linux', 'aarch64')).toBe('linux-arm64');
    expect(downloadPlatform('Linux', 'x86_64')).toBe('linux-x64');
    expect(downloadPlatform('macOS', '')).toBeNull();
    expect(downloadPlatform('Windows', 'x86')).toBe('win-x64');
    expect(downloadPlatform('Windows', 'x86_64')).toBe('win-x64');
    expect(downloadPlatform('Windows', 'arm64')).toBeNull();
    expect(downloadPlatform('Linux', 'unknown')).toBeNull();
  });
});

it.each([
  ['Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 Version/18.0 Safari/605.1.15', 0, 'macOS'],
  ['Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:140.0) Gecko/20100101 Firefox/140.0', 10, 'Windows'],
  ['Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 Chrome/140.0.0.0 Safari/537.36', 0, 'Linux'],
  ['Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 Version/18.0 Safari/605.1.15', 5, null],
  ['Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15', 5, null],
  ['Mozilla/5.0 (Linux; Android 15; Pixel 9) AppleWebKit/537.36 Chrome/140.0.0.0 Mobile', 5, null],
  ['Mozilla/5.0 (X11; CrOS x86_64 14541.0.0) AppleWebKit/537.36 Chrome/140.0.0.0', 0, null],
])('detects the desktop OS of %s', (userAgent, touchPoints, os) => {
  expect(detectOS(userAgent, touchPoints)).toBe(os);
});

it.each([
  ['Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:140.0) Gecko/20100101 Firefox/140.0', 'win-x64'],
  ['Mozilla/5.0 (Windows NT 10.0; WOW64; rv:140.0) Gecko/20100101 Firefox/140.0', 'win-x64'],
  ['Mozilla/5.0 (Windows NT 10.0; rv:140.0) Gecko/20100101 Firefox/140.0', null],
  ['Mozilla/5.0 (X11; Linux x86_64) Gecko/20100101 Firefox/140.0', 'linux-x64'],
  ['Mozilla/5.0 (Linux; Android 15) Mobile', null],
  ['Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) Version/18.0 Safari/605.1.15', null],
])('guesses the download platform from the user agent %s', (userAgent, id) => {
  expect(userAgentPlatform(userAgent)).toBe(id);
});
