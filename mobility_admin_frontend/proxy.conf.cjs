module.exports = {
  '/api/**': {
    target: process.env.OPENTRANSIT_LARAVEL_ORIGIN || 'http://localhost:8000',
    changeOrigin: true,
  },
};
