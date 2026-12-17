import tailwindcss from 'tailwindcss'
import autoprefixer from 'autoprefixer'

// Tailwind 预检会无条件输出未使用的 --tw-gradient-* 变量；本项目禁用渐变，构建时剔除。
const stripUnusedGradientVars = {
  postcssPlugin: 'strip-unused-gradient-vars',
  Declaration(decl) {
    if (decl.prop.startsWith('--tw-gradient')) decl.remove()
  },
}

export default {
  plugins: [tailwindcss(), stripUnusedGradientVars, autoprefixer()],
}
