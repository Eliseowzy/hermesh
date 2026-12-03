import HermeshSessions
import Testing

@Test func herSwitchHintEligibilityGuards() {
    let fresh = HerSwitchHint.State()
    #expect(HerSwitchHint.shouldShow(state: fresh, hasHer: true, isHerSelected: false, agentKnown: true, agentEmpty: false, rememberedHer: false))
    #expect(!HerSwitchHint.shouldShow(state: fresh, hasHer: false, isHerSelected: false, agentKnown: true, agentEmpty: false, rememberedHer: false))
    #expect(!HerSwitchHint.shouldShow(state: fresh, hasHer: true, isHerSelected: true, agentKnown: true, agentEmpty: false, rememberedHer: false))
    #expect(!HerSwitchHint.shouldShow(state: fresh, hasHer: true, isHerSelected: false, agentKnown: false, agentEmpty: false, rememberedHer: false))
    #expect(!HerSwitchHint.shouldShow(state: fresh, hasHer: true, isHerSelected: false, agentKnown: true, agentEmpty: true, rememberedHer: false))
    #expect(!HerSwitchHint.shouldShow(state: fresh, hasHer: true, isHerSelected: false, agentKnown: true, agentEmpty: false, rememberedHer: true))
}

@Test func herSwitchHintRetiresOnSeenShowsAndIgnoredSends() {
    var bySeen = HerSwitchHint.State()
    HerSwitchHint.markSeen(&bySeen)
    #expect(!HerSwitchHint.shouldShow(state: bySeen, hasHer: true, isHerSelected: false, agentKnown: true, agentEmpty: false, rememberedHer: false))

    var byShows = HerSwitchHint.State()
    for _ in 0..<HerSwitchHint.maxShows {
        #expect(HerSwitchHint.shouldShow(state: byShows, hasHer: true, isHerSelected: false, agentKnown: true, agentEmpty: false, rememberedHer: false))
        HerSwitchHint.recordShown(&byShows)
    }
    #expect(!HerSwitchHint.shouldShow(state: byShows, hasHer: true, isHerSelected: false, agentKnown: true, agentEmpty: false, rememberedHer: false))

    var bySends = HerSwitchHint.State()
    HerSwitchHint.recordIgnoredSend(&bySends)
    #expect(HerSwitchHint.shouldShow(state: bySends, hasHer: true, isHerSelected: false, agentKnown: true, agentEmpty: false, rememberedHer: false))
    HerSwitchHint.recordIgnoredSend(&bySends)
    #expect(bySends.seen)
    #expect(!HerSwitchHint.shouldShow(state: bySends, hasHer: true, isHerSelected: false, agentKnown: true, agentEmpty: false, rememberedHer: false))
}
