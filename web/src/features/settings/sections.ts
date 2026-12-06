export const settingsSections = ['connection', 'probes', 'filter', 'security', 'appearance'] as const
export type SettingsSection = typeof settingsSections[number]
