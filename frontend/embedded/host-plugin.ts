import { spawn } from 'node:child_process'
import { createRequire } from 'node:module'
import { fileURLToPath } from 'node:url'
import { readFile, readdir, stat } from 'node:fs/promises'
import { resolve, extname, sep, dirname } from 'node:path'

const frontend = fileURLToPath(new URL('../', import.meta.url))
const output = resolve(frontend, '.weknora-cache', String(process.pid))
const require = createRequire(import.meta.url)

interface HostServer {
  middlewares: {
    use(path: string, handler: (req: { url?: string }, res: { setHeader(name: string, value: string): void; end(body: Uint8Array): void }, next: (error?: unknown) => void) => void): unknown
  }
}

interface AssetEmitter {
  emitFile(asset: { type: 'asset'; fileName: string; source: Uint8Array }): string
}

async function buildEmbedded() {
  const vite = resolve(dirname(require.resolve('vite/package.json')), 'bin/vite.js')
  await new Promise<void>((done, reject) => {
    const child = spawn(process.execPath, [vite, 'build', '--config', 'vite.embedded.config.ts', '--outDir', output], {
      cwd: frontend,
      stdio: 'inherit',
      windowsHide: true,
      env: { ...process.env, NODE_OPTIONS: '--max-old-space-size=8192' },
    })
    child.once('error', reject)
    child.once('exit', code => code === 0 ? done() : reject(new Error(`WeKnora 分包构建失败：${code}`)))
  })
}

async function files(dir: string): Promise<string[]> {
  const entries = await readdir(dir, { withFileTypes: true })
  const groups = await Promise.all(entries.map(item => item.isDirectory() ? files(resolve(dir, item.name)) : [resolve(dir, item.name)]))
  return groups.flat()
}

export function weknoraHostPlugin() {
  let ready: Promise<void> | undefined
  const ensure = () => ready ??= buildEmbedded()
  return {
    name: 'weknora-host',
    async buildStart() {
      await ensure()
    },
    configureServer(server: HostServer) {
      server.middlewares.use('/weknora', async (req, res, next) => {
        try {
          await ensure()
          const path = resolve(output, '.' + decodeURIComponent((req.url || '/').split('?')[0]))
          if (!path.startsWith(output + sep) || !(await stat(path)).isFile()) return next()
          const mime: Record<string, string> = { '.js': 'text/javascript', '.css': 'text/css', '.json': 'application/json', '.svg': 'image/svg+xml', '.webp': 'image/webp', '.png': 'image/png', '.wasm': 'application/wasm', '.woff2': 'font/woff2' }
          res.setHeader('Content-Type', mime[extname(path)] || 'application/octet-stream')
          res.setHeader('Cache-Control', 'no-cache')
          res.end(await readFile(path))
        } catch (error) {
          next(error)
        }
      })
    },
    async generateBundle(this: AssetEmitter) {
      await ensure()
      for (const path of await files(output)) {
        this.emitFile({ type: 'asset', fileName: 'weknora/' + path.slice(output.length + 1).replace(/\\/g, '/'), source: await readFile(path) })
      }
    },
  }
}
