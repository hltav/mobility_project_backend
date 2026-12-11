module.exports = {
  "/api/**": {
    target: process.env.OPENTRANSIT_LARAVEL_ORIGIN || "http://127.0.0.1:8000",
    changeOrigin: true,
  },
};
