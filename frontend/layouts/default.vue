<script setup lang="ts">
// Port of the page shell in vnoj/templates/base.html:399-448. The ids are what
// base.scss styles against — #page-container paints the page background and
// side borders, #content sets the 52px offset under the fixed navbar, and the
// footer is absolutely positioned against #page-container.
const { theme } = useTheme()
</script>

<template>
  <div>
    <!-- Clip path for the rating donut in RatingNumber; base.html:227-231
         declares it once per page for the same reason. -->
    <svg width="0" height="0" style="display: block">
      <defs>
        <clipPath id="rating-clip"><circle cx="8" cy="8" r="7" /></clipPath>
      </defs>
    </svg>

    <SiteNavbar />
    <ContestInfoBanner />

    <div id="page-container" :data-theme="theme">
      <br />
      <main id="content">
        <!-- Pages render their own title row: either <h2>+<hr> or a .tabs bar,
             mirroring base.html's title_row / title_ruler blocks. -->
        <slot />
      </main>

      <footer>
        <span id="footer-content">
          <br />
          proudly powered by
          <a style="color: #808080" href="https://dmoj.ca" target="_blank" rel="noopener"><b>DMOJ</b></a>
          |
          follow us on
          <a style="color: #808080" href="https://github.com/VNOI-Admin/OJ" target="_blank" rel="noopener"><b>Github</b></a>
          and
          <a style="color: #808080" href="https://www.facebook.com/vnoi.wiki" target="_blank" rel="noopener"><b>Facebook</b></a>
        </span>
      </footer>
    </div>
  </div>
</template>

<style scoped>
#page-container {
  min-height: 100vh;
}

#page-container footer {
  box-sizing: border-box;
  height: auto;
  min-height: 40px;
  padding: 0 10px 8px;
  line-height: 1.4;
}

#page-container[data-theme='dark'] footer,
#page-container[data-theme='dark'] #footer-content,
#page-container[data-theme='dark'] footer a {
  color: #b5b5b5 !important;
}

@media (max-width: 600px) {
  #page-container {
    padding-bottom: 64px;
  }

  #page-container footer {
    font-size: 12.5px;
    padding: 8px 10px 10px;
  }

  #footer-content br {
    display: none;
  }
}
</style>
