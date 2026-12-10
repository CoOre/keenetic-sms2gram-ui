export type Observation<T> = { value: T | null; at: string; stale: boolean };
export type Overview = {
  modem: Observation<{ operator: string; sim: string; connected: boolean | null }>;
  ndms: Observation<{ count: number; free: number | null; total: number | null }>;
  sim: Observation<string>;
  queue: Observation<number>;
  watch: Observation<boolean>;
};
export type TrustedNumber = { number: string; forward: boolean; commands: boolean; scripts: boolean; reboot: boolean };
export type Directory = { numbers: TrustedNumber[]; revision: string };
