<script setup lang="ts">
import { windowsSetupCopy } from './windows-setup-copy';

defineProps<{ hideIntro?: boolean }>();
const providers = [
  {
    id: 'claude',
    name: 'Claude Code',
    status: 'claude auth status',
    login: 'claude auth login',
    reference: 'https://code.claude.com/docs/en/cli-reference',
  },
  {
    id: 'codex',
    name: 'Codex',
    status: 'codex login status',
    login: 'codex login',
    reference: 'https://developers.openai.com/codex/cli/reference/',
  },
] as const;
// On Windows the tools live in the Lykeion Linux environment, not in PowerShell.
const wsl = typeof window !== 'undefined' ? window.lykeionDesktop?.wsl : undefined;
// The terminal is a separate window; a failure to open it shows nothing here.
const openTerminal = () => void wsl?.openTerminal().catch(() => {});
</script>
<template>
  <p v-if="!hideIntro">
    Install and sign in to at least one tool on this computer using the official
    <a href="https://code.claude.com/docs/en/setup" target="_blank" rel="noopener noreferrer"
      >Claude Code</a
    >
    or
    <a href="https://developers.openai.com/codex/cli/" target="_blank" rel="noopener noreferrer"
      >Codex</a
    >
    guide.
  </p>
  <div class="sign-in-check">
    <template v-if="wsl">
      <p class="sign-in-title">{{ windowsSetupCopy.terminal.title }}</p>
      <p>
        <button type="button" class="button" @click="openTerminal">
          {{ windowsSetupCopy.terminal.open }}
        </button>
      </p>
    </template>
    <p v-else class="sign-in-title">Check provider sign-in in your terminal</p>
    <p v-for="provider in providers" :key="provider.id">
      For {{ provider.name }}, run <code>{{ provider.status }}</code> to check or
      <code>{{ provider.login }}</code> to sign in.<br />
      <a :href="provider.reference" target="_blank" rel="noopener noreferrer"
        >{{ provider.name }} command reference</a
      >
    </p>
  </div>
</template>
