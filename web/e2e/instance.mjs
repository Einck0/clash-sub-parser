import fs from 'node:fs'
import path from 'node:path'

// Both hosted acceptance and the local resource owner hand off this manifest.
// There is deliberately no BASE_URL/default production endpoint or build fallback.
export function readInstance() {
  const manifestPath = process.env.CSP_ACCEPTANCE_INSTANCE
  if (!manifestPath) throw new Error('Use the supervised acceptance entry; CSP_ACCEPTANCE_INSTANCE is required')
  const stat = fs.lstatSync(manifestPath)
  if (!stat.isFile() || stat.isSymbolicLink() || (stat.mode & 0o077) || stat.uid !== process.getuid()) {
    throw new Error('Instance manifest must be an owned private regular file')
  }
  const instance = JSON.parse(fs.readFileSync(manifestPath, 'utf8'))
  const origin = new URL(instance.origin)
  if (origin.origin !== instance.origin || origin.hostname !== '127.0.0.1' || origin.protocol !== 'http:' ||
      !origin.port || ['17000', '18080'].includes(origin.port) || origin.username || origin.password ||
      !instance.allowedOrigins?.includes(instance.origin)) throw new Error('Not an isolated loopback instance')
  if (!/^[a-f0-9]{40}$/.test(instance.sourceSha) || !instance.artifactKind ||
      !(instance.imageDigest || instance.binaryChecksum) || !instance.ownershipFile ||
      !Number.isFinite(Date.parse(instance.deadlineUtc)) || Date.parse(instance.deadlineUtc) <= Date.now()) {
    throw new Error('Missing source identity, ownership or live deadline')
  }
  const ownership = fs.lstatSync(instance.ownershipFile)
  if (!ownership.isFile() || ownership.isSymbolicLink() || ownership.uid !== process.getuid() || (ownership.mode & 0o077)) {
    throw new Error('Invalid private ownership record')
  }
  let token = ''
  if (instance.authSecretFile) {
    const secretStat = fs.lstatSync(instance.authSecretFile)
    if (!secretStat.isFile() || secretStat.isSymbolicLink() || secretStat.uid !== process.getuid() || (secretStat.mode & 0o077)) {
      throw new Error('Invalid private authentication file')
    }
    const secretText = fs.readFileSync(instance.authSecretFile, 'utf8').trim()
    token = instance.authSecretField ? JSON.parse(secretText)[instance.authSecretField] : secretText
    if (typeof token !== 'string') throw new Error('Missing authentication field')
  }
  return { ...instance, token, privateDir: path.dirname(manifestPath) }
}

export const instance = readInstance()
