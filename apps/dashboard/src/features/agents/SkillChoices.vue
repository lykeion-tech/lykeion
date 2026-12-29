<script setup lang="ts">
import { computed, ref } from 'vue';
import { useSkillLibrary } from '../../api/queries';
defineProps<{ disabled?: boolean }>();
const chosen = defineModel<string[]>({ required: true });
const library = useSkillLibrary();
const search = ref('');
const options = computed(() =>
  [...new Set([...chosen.value, ...(library.data.value ?? []).map((s) => s.name)])]
    .sort()
    .filter((name) => name.toLowerCase().includes(search.value.toLowerCase())),
);
</script>
<template>
  <label class="picker-label" for="agent-skill-search">Choose skills</label>
  <input
    id="agent-skill-search"
    v-model="search"
    class="picker-search"
    type="search"
    placeholder="Search skills…"
    aria-label="Search skills"
    @keydown.enter.prevent
  />
  <fieldset class="capability-list" :disabled="disabled" aria-label="Skills">
    <label v-for="skill in options" :key="skill"
      ><input v-model="chosen" type="checkbox" :value="skill" />{{ skill }}</label
    >
  </fieldset>
  <p v-if="!options.length" class="picker-empty" role="status">No skills found.</p>
</template>
<style scoped src="./capability-choices.css"></style>
