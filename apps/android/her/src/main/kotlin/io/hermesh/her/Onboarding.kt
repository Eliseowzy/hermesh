package io.hermesh.her

import io.hermesh.kit.localizedStandardCompare
import java.net.URI
import java.time.Instant

// Her's onboarding while the environment shown has no model that works (docs/her-server.md §9.2, the Mac's
// onboarding.ts): Her speaks first, but no model can speak yet, so the app writes every message on Her's behalf and
// never sends any of it to her or keeps it in her's conversation. Here: what is said, the steps between, and the
// providers and Token Plans offered. The page words and draws it.
//
// A value: each step returns the onboarding after it (itself when the step does not apply now).

data class HerOnboarding(
    val said: List<Said> = listOf(Said.Greeting),
    val step: Step = Step.CHOOSE,
    /** When it began; once done, when that was. */
    val at: Instant,
    /** The provider (or Token Plan) whose key is asked for. */
    val provider: String? = null,
    val connected: Connected? = null,
    val done: Done? = null,
) {
    /** A message of the onboarding: Her's, as the app writes it, or what the owner chose. */
    sealed class Said {
        data object Greeting : Said()
        data object Browser : Said()
        data object SignInCancelled : Said()
        data object WhichProvider : Said()
        data object WhichPlan : Said()
        data object WhichWay : Said()
        data class SignedIn(val account: String?) : Said()
        data class SignInFailed(val message: String) : Said()
        data class KeyFailed(val message: String) : Said()
        data class PasteKey(val provider: String) : Said()
        data class KeyUnverified(val provider: String) : Said()
        data class KeyRejected(val provider: String, val message: String) : Said()
        data object OwnerChatGPT : Said()
        data object OwnerPlan : Said()
        data object OwnerKey : Said()
        data object OwnerOtherWay : Said()
        data class OwnerProvider(val provider: String) : Said()

        val byOwner: Boolean get() = this == OwnerChatGPT || this == OwnerPlan || this == OwnerKey || this == OwnerOtherWay || this is OwnerProvider
    }

    /**
     * Choosing a way; the ChatGPT sign-in under way, or being stopped; choosing a provider for a key, or a Token Plan;
     * its key asked for, or being checked; connected, until the conversation opens on a model; done.
     */
    enum class Step { CHOOSE, SIGNING_IN, STOPPING, PROVIDER, PLAN, KEY, CHECKING, CONNECTING, DONE }

    sealed class Connected {
        data object ChatGPT : Connected()
        data class Key(val provider: String) : Connected()
    }

    /**
     * Once done: the model Her talks with, and where the onboarding stays: in that conversation, after its row `after`
     * (first for null).
     */
    data class Done(val model: String, val session: String?, val after: String?)

    // Each way on changes nothing when it does not apply now: an answer that comes after the onboarding moved on.

    fun chooseChatGPT(): HerOnboarding =
        if (step != Step.CHOOSE) this else copy(step = Step.SIGNING_IN, said = said + Said.OwnerChatGPT + Said.Browser)

    /**
     * Another way: while the sign-in is under way, it is stopped, and Her answers once it has; while a provider, a
     * Token Plan or a key is asked for, Her asks which way at once.
     */
    fun otherWay(): HerOnboarding = when (step) {
        Step.SIGNING_IN -> copy(step = Step.STOPPING, said = said + Said.OwnerOtherWay)
        Step.PROVIDER, Step.PLAN, Step.KEY -> copy(step = Step.CHOOSE, provider = null, said = said + Said.OwnerOtherWay + Said.WhichWay)
        else -> this
    }

    fun signInEnded(r: HerSignInEnd): HerOnboarding {
        if (step != Step.SIGNING_IN && step != Step.STOPPING) return this
        return when (r) {
            is HerSignInEnd.Connected -> copy(step = Step.CONNECTING, connected = Connected.ChatGPT, said = said + Said.SignedIn(r.account))
            HerSignInEnd.Cancelled -> copy(step = Step.CHOOSE, said = said + Said.SignInCancelled)
            is HerSignInEnd.Failed -> copy(step = Step.CHOOSE, said = said + Said.SignInFailed(r.why))
        }
    }

    fun choosePlan(): HerOnboarding = if (step != Step.CHOOSE) this else copy(step = Step.PLAN, said = said + Said.OwnerPlan + Said.WhichPlan)

    fun chooseKey(): HerOnboarding = if (step != Step.CHOOSE) this else copy(step = Step.PROVIDER, said = said + Said.OwnerKey + Said.WhichProvider)

    /** A provider or a Token Plan picked: from the question, or another one while a key is asked for. */
    fun pickProvider(id: String): HerOnboarding =
        if (step != Step.PROVIDER && step != Step.PLAN && step != Step.KEY) this
        else copy(step = Step.KEY, provider = id, said = said + Said.OwnerProvider(id) + Said.PasteKey(id))

    fun checking(): HerOnboarding = if (step == Step.KEY) copy(step = Step.CHECKING) else this

    /** her saved the key; one it could not check with the provider is said to be so. */
    fun keySaved(verified: Boolean): HerOnboarding {
        val provider = provider
        if (step != Step.CHECKING || provider == null) return this
        return copy(said = if (verified) said else said + Said.KeyUnverified(provider), step = Step.CONNECTING, connected = Connected.Key(provider))
    }

    /**
     * her did not save the key: the provider refused it (her's error kind key_rejected, with why), or it failed
     * otherwise. The key is asked for again.
     */
    fun keyFailed(e: Throwable): HerOnboarding {
        val provider = provider
        if (step != Step.CHECKING || provider == null) return this
        val line = if (e is HerRPCError && e.kind == "key_rejected") Said.KeyRejected(provider, e.message) else Said.KeyFailed(e.message ?: e.toString())
        return copy(said = said + line, step = Step.KEY)
    }

    /** The conversation opened on a model, however it was connected (the console's too). */
    fun finish(model: String, session: String?, after: String?, at: Instant): HerOnboarding =
        if (step == Step.DONE) this else copy(step = Step.DONE, at = at, done = Done(model, session, after))

    /** What goes under one of Her's messages: the ways, the sign-in's, the providers, the Token Plans, or the key's field. */
    enum class Control { WAYS, BROWSER, PROVIDERS, PLANS, KEY }

    /** Which of Her's messages get controls, by index: Her's last; while a key is asked for, its question keeps its choices. */
    val controls: Map<Int, Control>
        get() {
            val last = said.size - 1
            return when (step) {
                Step.CHOOSE -> mapOf(last to Control.WAYS)
                Step.SIGNING_IN -> mapOf(last to Control.BROWSER)
                Step.PROVIDER -> mapOf(last to Control.PROVIDERS)
                Step.PLAN -> mapOf(last to Control.PLANS)
                Step.KEY, Step.CHECKING -> {
                    val at = mutableMapOf(last to Control.KEY)
                    val question = said.indexOfLast { it == Said.WhichProvider || it == Said.WhichPlan }
                    if (question >= 0) at[question] = if (said[question] == Said.WhichPlan) Control.PLANS else Control.PROVIDERS
                    at
                }
                else -> emptyMap()
            }
        }
}

/** How a sign-in ended: her's words and the account, never a token. */
sealed class HerSignInEnd {
    data class Connected(val account: String?) : HerSignInEnd()
    data class Failed(val why: String) : HerSignInEnd()
    data object Cancelled : HerSignInEnd()
}

/** The providers people know best, first, in this order (Google's is `google`, or `gemini`). */
private val known = listOf("deepseek", "openai", "anthropic", "google", "gemini", "kimi", "qwen", "glm")

private fun ranked(order: List<String>) = Comparator<HerProvider> { a, b ->
    val ra = order.indexOf(a.id).let { if (it < 0) order.size else it }
    val rb = order.indexOf(b.id).let { if (it < 0) order.size else it }
    if (ra != rb) ra - rb else localizedStandardCompare(a.name, b.name)
}

/**
 * The providers offered for a key, at most five: those that take one and aren't token plans, the best known first,
 * then by name. The Anthropic-compatible DeepSeek endpoint is the same account as DeepSeek.
 */
fun herKeyChoices(providers: List<HerProvider>): List<HerProvider> =
    providers.filter { it.auth == "api_key" && !it.plan && it.id != "deepseek-anthropic" }.sortedWith(ranked(known)).take(5)

/** The Token Plans in the console's order (her/apps/console providers.tsx), then by name. */
private val plans = listOf("bailian-token-plan", "tencent-token-plan", "volcengine-agent-plan", "volcengine-coding-plan", "zai-coding-plan", "zhipu-coding-plan", "opencode-go")

/** The Token Plans offered: all that her knows. */
fun herPlanChoices(providers: List<HerProvider>): List<HerProvider> = providers.filter { it.plan }.sortedWith(ranked(plans))

private val keyPages = mapOf(
    "deepseek" to "https://platform.deepseek.com/api_keys",
    "openai" to "https://platform.openai.com/api-keys",
    "anthropic" to "https://console.anthropic.com/settings/keys",
    "google" to "https://aistudio.google.com/apikey",
)

/** Where a key is made: a Token Plan's own page, else the one the app knows for the provider. */
fun herKeyPage(provider: String, plan: URI? = null): URI? = plan ?: keyPages[provider]?.let(::URI)

/** Where the onboarding goes in the conversation. */
sealed class HerOnboardingPlace {
    data object Hidden : HerOnboardingPlace()
    data object First : HerOnboardingPlace()
    data class After(val key: String) : HerOnboardingPlace()
}

/**
 * Under way, it is the last thing, while no model works there and while one connected is coming. Done, it stays where
 * it was, in its own conversation only (a cleared one starts without it).
 */
fun herOnboardingPlace(f: HerOnboarding?, noModel: Boolean, session: String?, last: String?): HerOnboardingPlace {
    if (f == null) return HerOnboardingPlace.Hidden
    f.done?.let { done ->
        return if (done.session == session) done.after?.let(HerOnboardingPlace::After) ?: HerOnboardingPlace.First else HerOnboardingPlace.Hidden
    }
    if (!noModel && f.step != HerOnboarding.Step.CONNECTING) return HerOnboardingPlace.Hidden
    return last?.let(HerOnboardingPlace::After) ?: HerOnboardingPlace.First
}

/** A moment in milliseconds since 1970, as Swift's timeIntervalSince1970 * 1000. */
fun epochMillis(at: Instant): Double = at.epochSecond * 1000.0 + at.nano / 1e6

/** The rows with the onboarding's in its place; without it when it does not show, or its place is gone. */
fun herWithOnboarding(items: List<HerItem>, place: HerOnboardingPlace, at: Instant): List<HerItem> {
    val row = HerItem("onboarding", epochMillis(at), HerItem.Kind.Onboarding)
    return when (place) {
        HerOnboardingPlace.Hidden -> items
        HerOnboardingPlace.First -> listOf(row) + items
        is HerOnboardingPlace.After -> {
            val i = items.indexOfFirst { it.key == place.key }
            if (i < 0) items else items.toMutableList().also { it.add(i + 1, row) }
        }
    }
}
