export const repository = "https://github.com/LeonBerner/jidoka";
const docs = `${import.meta.env.BASE_URL}docs/`;

export const links = {
  docs,
  quickStart: `${docs}quick-start/`,
  pipelines: `${docs}pipelines/`,
  merging: `${docs}merging/`,
  security: `${docs}security/`,
  trustModel: `${docs}security/#trust-model`,
  github: repository,
  releases: `${repository}/releases`,
  license: `${repository}/blob/main/LICENSE`,
};
