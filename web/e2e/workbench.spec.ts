import { expect, test, type Page } from '@playwright/test'
import { execFileSync } from 'node:child_process'
import { readFile, writeFile } from 'node:fs/promises'
import { resolve } from 'node:path'

const cli = process.env.CHRONOS_CLI_PATH ?? resolve('..', 'bin', 'chronos')
const trustKey = process.env.CHRONOS_PUBLIC_KEY_PATH ?? resolve('..', '.local', 'demo-data', 'trusted-public.pem')

async function openDemo(page: Page) {
  await page.goto('/')
  await page.getByRole('button', { name: 'Open demo workbench' }).click()
  await expect(page.getByRole('heading', { name: 'Overview', exact: true })).toBeVisible()
}

test('historical navigation, comparison, original evidence and offline signed export', async ({ page }, testInfo) => {
  const pageErrors: string[] = []
  page.on('pageerror', error => pageErrors.push(error.message))
  await openDemo(page)
  const nav = page.getByRole('navigation', { name: 'Workbench navigation' })
  await nav.getByRole('link', { name: 'Timeline', exact: true }).click()
  const time = page.getByLabel('Observation time (UTC)')
  await time.fill('2026-01-15T09:00:00')
  await expect(page.getByLabel('Resolved knowledge revision')).toContainText('Revision')
  await expect(page.getByText('15 Jan 2026, 09:00:00 UTC', { exact: false }).first()).toBeVisible()
  await expect(page.getByRole('img', { name: 'Evidence-backed cloud infrastructure graph' })).toBeVisible()
  await page.getByRole('link', { name: 'Browse infrastructure' }).click()
  await page.getByRole('table', { name: 'Resources' }).getByRole('button', { name: 'chronos-synthetic-evidence', exact: true }).click()
  await expect(page.getByText('Recorded configuration', { exact: true })).toBeVisible()
  await expect(page.getByText('Supporting evidence', { exact: true })).toBeVisible()
  await nav.getByRole('link', { name: 'Compare states' }).click()
  await page.getByLabel('Before observation time (UTC)').fill('2026-01-15T09:00:00')
  await page.getByLabel('After observation time (UTC)').fill('2026-01-15T11:00:00')
  await page.getByRole('button', { name: 'Run comparison' }).click()
  await expect(page.getByRole('heading', { name: 'Comparison results' })).toBeVisible()
  await expect(page.getByText('chronos-synthetic-evidence', { exact: true })).toBeVisible()
  await expect(page.getByText('Finding changes', { exact: true }).first()).toBeVisible()
  await nav.getByRole('link', { name: 'Timeline', exact: true }).click()
  const timeline = page.getByRole('table', { name: 'Historical activity records' })
  const audit = timeline.getByRole('button', { name: 'PutBucketPublicAccessBlock', exact: true }).first()
  await audit.click()
  await expect(page.getByText('Ingestion time', { exact: true })).toBeVisible()
  await page.screenshot({ path: testInfo.outputPath('timeline.png'), fullPage: true })
  await page.getByRole('link', { name: /\/Records\// }).first().click()
  await expect(page.getByRole('heading', { name: 'Artifact details' })).toBeVisible()
  await expect(page.getByText('SHA-256', { exact: true })).toBeVisible()
  await page.getByRole('link', { name: 'Use in investigation' }).click()
  const caseTitle = 'Synthetic export browser check ' + Date.now()
  await page.getByLabel('Title').fill(caseTitle)
  await page.getByRole('button', { name: 'Add annotation' }).click()
  const dialog = page.getByRole('dialog', { name: 'Add annotation' })
  await dialog.getByLabel('Note').fill('Synthetic browser review recorded the evidence locator.')
  await dialog.getByRole('button', { name: 'Add to draft' }).click()
  await page.getByRole('button', { name: 'Create investigation' }).click()
  await expect(page.getByRole('heading', { name: caseTitle, exact: true })).toBeVisible()
  await page.getByRole('button', { name: 'Export signed bundle' }).click()
  const bundle = page.getByRole('button', { name: 'Download signed bundle' }).first()
  await expect(bundle).toBeVisible({ timeout: 20_000 })
  const downloadPromise = page.waitForEvent('download')
  await bundle.click()
  const download = await downloadPromise
  const archive = testInfo.outputPath('investigation.tar')
  await download.saveAs(archive)
  const verified = execFileSync(cli, ['verify', archive, '--public-key', trustKey], { encoding: 'utf8' })
  expect(JSON.parse(verified)).toMatchObject({ valid: true })
  const changed = await readFile(archive)
  const manifestLength = parseInt(changed.subarray(124, 136).toString('ascii').replace(/\0.*$/, ''), 8)
  const firstEntryContents = 1024 + Math.ceil(manifestLength / 512) * 512
  expect(firstEntryContents).toBeLessThan(changed.length)
  changed[firstEntryContents] ^= 1
  const corrupt = testInfo.outputPath('modified.tar')
  await writeFile(corrupt, changed)
  expect(() => execFileSync(cli, ['verify', corrupt, '--public-key', trustKey], { stdio: 'pipe' })).toThrow()
  expect(pageErrors).toEqual([])
})

test('earlier knowledge and recording uncertainty are queryable', async ({ page }) => {
  await openDemo(page)
  await page.getByRole('navigation').getByRole('link', { name: 'Timeline', exact: true }).click()
  await page.getByLabel('Observation time (UTC)').fill('2026-01-15T10:00:00')
  await page.getByLabel('Knowledge revision', { exact: true }).selectOption('2')
  await expect(page.getByLabel('Resolved knowledge revision')).toHaveText('Revision 2')
  await page.getByLabel('Knowledge revision', { exact: true }).selectOption('latest')
  await expect(page.getByLabel('Resolved knowledge revision')).not.toHaveText('Revision 2')
  await page.getByLabel('Observation time (UTC)').fill('2026-01-15T11:45:00')
  await expect(page.getByText(/Gap from .*11:40/).first()).toBeVisible()
})

test('authentication and malformed demo uploads report real API errors', async ({ page, request }) => {
  expect((await request.get('/api/v1/state')).status()).toBe(401)
  await openDemo(page)
  const denied = await page.request.get('/api/v1/state', { headers: { 'X-Chronos-Workspace': 'unassigned-workspace' } })
  expect([403, 404]).toContain(denied.status())
  await page.getByRole('navigation').getByRole('link', { name: 'Imports' }).click()
  await page.getByLabel('Evidence file').setInputFiles({
    name: 'broken.json', mimeType: 'application/json', buffer: Buffer.from('{incomplete'),
  })
  await page.getByRole('button', { name: 'Queue import' }).click()
  await expect(page.getByRole('alert')).toContainText(/bundled synthetic evidence/i)
})
