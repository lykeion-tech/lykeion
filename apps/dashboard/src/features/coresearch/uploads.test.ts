import { expect, it } from 'vitest';
import { ApiError } from '../../api/client';
import { useUploads } from './uploads';

it.each([
  ['a lost connection', new Error('Connection lost while uploading'), true],
  ['a server failure', new ApiError(503, 'unavailable'), true],
  ['a refusal', new ApiError(413, 'too large'), false],
  ['an account change', new DOMException('The account changed', 'AbortError'), false],
])('after %s, offers a retry or not', async (_name, error, retryable) => {
  const uploads = useUploads();
  await uploads.start([{ name: 'paper.pdf', send: () => Promise.reject(error) }]);
  expect(uploads.rows.value).toMatchObject([{ error: error.message, retryable }]);
  expect(uploads.busy.value).toBe(false);
});
