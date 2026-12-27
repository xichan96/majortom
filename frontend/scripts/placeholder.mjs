import fs from 'node:fs'
fs.mkdirSync('dist', { recursive: true })
fs.writeFileSync('dist/embed-placeholder.html', '<!doctype html><meta charset="utf-8"><p>majortom frontend 未构建：请在 frontend/ 执行 npm run build</p>')
