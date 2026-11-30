<script lang="ts">
  import type { BleState } from './types';
  import SectionCard from '../../components/SectionCard.svelte';
  import FieldRow from '../../components/FieldRow.svelte';
  import Toggle from '../../components/Toggle.svelte';

  export let state: BleState;

  $: expanded = state.rpcEnabledField;
</script>

<SectionCard tag="ble" title="Bluetooth (Gen 2+)" bind:open={state.open} forceOpen={expanded}>
  <p class="sa-form-hint">
    Shelly firmware 2.0.0 removed the global BLE enable flag — Bluetooth now auto-activates whenever
    scanning is enabled. Observer mode is gone since 1.5.0; only RPC over BLE remains configurable.
  </p>
  <div class="sa-form-grid">
    <div data-span="6">
      <FieldRow label="Enable RPC over BLE" bind:enabled={state.rpcEnabledField}>
        <Toggle
          bind:checked={state.rpcEnabled}
          disabled={!state.rpcEnabledField}
          label={state.rpcEnabled ? 'On' : 'Off'}
        />
      </FieldRow>
    </div>
  </div>
</SectionCard>
