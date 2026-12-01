export interface AcceptanceInstance {
  sourceSha: string
  artifactKind: string
  imageDigest?: string
  binaryChecksum?: string
  origin: string
  allowedOrigins: string[]
  authSecretFile?: string
  authSecretField?: string
  ownershipFile: string
  deadlineUtc: string
  token: string
  privateDir: string
}
export function readInstance(): AcceptanceInstance
export const instance: AcceptanceInstance
