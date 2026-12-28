// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest';
import {
  allOf,
  answer,
  button,
  closeLab,
  field,
  fill,
  key,
  page,
  press,
  refuse,
  sent,
  settle,
  show,
} from '../../../../../tests/lab';
import SignInView from './SignInView.vue';

afterEach(closeLab);

async function askForCode() {
  await show(SignInView, {}, { 'POST /auth/send-code': undefined });
  await fill('Email', ' ada@lab.test ');
  await press('Continue with email');
}

it('sends a code to the trimmed address and moves to the first digit', async () => {
  await askForCode();
  expect(sent('POST', '/auth/send-code')[0]!.body).toEqual({ email: 'ada@lab.test' });
  expect(page()).toContain('Check your email');
  expect(document.activeElement).toBe(field('Digit 1'));
  expect(button('Sign in')).toHaveProperty('disabled', true);
});

it('does not ask for a code without an address', async () => {
  await show(SignInView);
  await fill('Email', 'ada');
  await press('Continue with email');
  expect(sent('POST', '/auth/send-code')).toHaveLength(0);
});

it('says why a code could not be sent', async () => {
  await show(
    SignInView,
    {},
    { 'POST /auth/send-code': refuse(429, 'Too many codes. Wait a minute.') },
  );
  await fill('Email', 'ada@lab.test');
  await press('Continue with email');
  expect(document.querySelector('[role="alert"]')?.textContent).toBe(
    'Too many codes. Wait a minute.',
  );
  expect(page()).toContain('Sign in');
});

it('clears a wrong code and returns to the first digit', async () => {
  await askForCode();
  answer({ 'POST /auth/verify-code': refuse(401, 'invalid code') });
  await fill('Digit 1', '000000');
  expect(page()).toContain('That code is wrong or has expired.');
  expect(allOf('.codes input').map((el) => (el as HTMLInputElement).value)).toEqual(
    Array(6).fill(''),
  );
  expect(document.activeElement).toBe(field('Digit 1'));
});

it('shows any other refusal as the server worded it', async () => {
  await askForCode();
  answer({ 'POST /auth/verify-code': refuse(503, 'Sign-in is paused.') });
  await fill('Digit 1', '000000');
  expect(page()).toContain('Sign-in is paused.');
});

it('steps back on backspace, sends another code, and lets the address change', async () => {
  await askForCode();
  await fill('Digit 1', '1');
  expect(document.activeElement).toBe(field('Digit 2'));
  await key(field('Digit 2'), 'Backspace');
  expect(document.activeElement).toBe(field('Digit 1'));
  await press('Send again');
  expect(sent('POST', '/auth/send-code')).toHaveLength(2);
  await press('Use another email');
  expect(field('Email').value.trim()).toBe('ada@lab.test');
});

it('hands the browser to Google', async () => {
  const location = { href: '' };
  await show(SignInView);
  vi.stubGlobal(
    'window',
    new Proxy(window, { get: (w, k) => (k === 'location' ? location : Reflect.get(w, k)) }),
  );
  button('Continue with Google').click();
  expect(location.href).toBe('/auth/google');
  await settle();
});

// Last: an accepted code leaves the app verifying the account until it reloads.
it('spreads a pasted code over the boxes, ignores what is not a digit, and verifies once', async () => {
  await askForCode();
  answer({ 'POST /auth/verify-code': undefined });
  await fill('Digit 1', '12 34-56');
  expect(sent('POST', '/auth/verify-code').map((r) => r.body)).toEqual([
    { email: 'ada@lab.test', code: '123456' },
  ]);
});
