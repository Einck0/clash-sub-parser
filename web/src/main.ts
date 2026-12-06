import { createApplication } from './app/bootstrap'
import './shared/ui/tokens.css'
import './app/style.css'

const { app } = createApplication()
app.mount('#app')
