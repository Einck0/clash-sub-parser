// Application composition owns domain dictionaries; shared never imports a feature.
import { zh as baseZh, en as baseEn } from '../shared/i18n/messages'
import { zh as exportZh, en as exportEn } from '../features/exports/messages'
import { zh as overviewZh, en as overviewEn } from '../features/overview/messages'
import { zh as sourceZh, en as sourceEn } from '../features/sources/messages'
import { zh as dnsZh, en as dnsEn } from '../features/dns/messages'
import { zh as nodeZh, en as nodeEn } from '../features/nodes/messages'
import { zh as probeZh, en as probeEn } from '../features/probes/messages'
import { zh as groupZh, en as groupEn } from '../features/groups/messages'
import { zh as ruleZh, en as ruleEn } from '../features/rules/messages'
import { zh as chainZh, en as chainEn } from '../features/chains/messages'
import { zh as settingsZh, en as settingsEn } from '../features/settings/messages'
export const zh = { ...baseZh, exportDesk: exportZh, overviewDesk: overviewZh, sourceEditor: sourceZh, dnsDesk: dnsZh, nodeDesk: nodeZh, probeDesk: probeZh, groupDesk: groupZh, ruleDesk: ruleZh, chainDesk: chainZh, settingsDesk: settingsZh }
export const en = { ...baseEn, exportDesk: exportEn, overviewDesk: overviewEn, sourceEditor: sourceEn, dnsDesk: dnsEn, nodeDesk: nodeEn, probeDesk: probeEn, groupDesk: groupEn, ruleDesk: ruleEn, chainDesk: chainEn, settingsDesk: settingsEn }
