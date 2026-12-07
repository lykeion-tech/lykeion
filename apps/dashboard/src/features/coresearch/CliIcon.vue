<script setup lang="ts">
import { cliIconPaths } from '../../../../../packages/cli-icons';
import { backendLabel } from '../../lib/backends';
defineProps<{ cli: string }>();
// Mixed versions: a harness this build doesn't know gets a generic mark.
const GENERIC = 'M8 5l-6 7 6 7 1.5-1.4L4.8 12l4.7-5.6L8 5zm8 0l-1.5 1.4L19.2 12l-4.7 5.6L16 19l6-7-6-7z';
const paths: Record<string, string> = cliIconPaths;
</script>
<template>
  <svg
    viewBox="0 0 24 24"
    width="1em"
    height="1em"
    :fill="cli === 'claude' ? '#D97757' : 'currentColor'"
    :fill-rule="cli === 'claude' || cli === 'codex' ? 'nonzero' : 'evenodd'"
    role="img"
    :aria-label="backendLabel(cli)"
  >
    <path :d="paths[cli] ?? GENERIC" />
  </svg>
</template>
